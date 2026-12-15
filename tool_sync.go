package main

import (
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"text/tabwriter"
)

// toolSyncItem 是一个工具在本次 sync 里的结果。
type toolSyncItem struct {
	ID      string `json:"id"`
	Manager string `json:"manager,omitempty"`
	Action  string `json:"action"` // installed|upgraded|downgraded|skipped|planned|blocked|error
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// registerToolDrivers 按配置注册内置 tool driver：release / npm / brew / self。
func registerToolDrivers(cfg config) {
	gh := newReleaseDriver(cfg)
	registerDriver("tool", "release", gh)
	registerDriver("tool", "npm", &npmDriver{})
	registerDriver("tool", "brew", &brewDriver{})
	registerDriver("tool", "self", &selfDriver{gh: gh})
}

// unitMatchesMachine 判断本机是否在 unit.Machines 里（缺省 ["*"]）。
func unitMatchesMachine(u Unit, machine string) bool {
	if len(u.Machines) == 0 {
		return true
	}
	for _, pattern := range u.Machines {
		if pattern == "*" || pattern == machine {
			return true
		}
		if ok, err := path.Match(pattern, machine); err == nil && ok {
			return true
		}
	}
	return false
}

// toolInstallDir 算出一个工具最终装到哪：--dir 覆盖 > unit.install.dir > 配置 [tools].dir。
func toolInstallDir(u Unit, cfg config, override string) string {
	switch {
	case override != "":
		return override
	case u.Install.Dir != "":
		return expandHome(u.Install.Dir)
	default:
		return cfg.toolsDir()
	}
}

// cmdToolSync 把 tools.lock.d/ 收敛到本机：可升可降，校验失败不安装。
func cmdToolSync(args []string) int {
	fs := flag.NewFlagSet("tool sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root, jsonOut := commonFlags(fs)
	fs.String("only", "tools", "同步范围（与 skills sync 共用，忽略）")
	fs.String("from", "", "（工具同步不使用）")
	fs.String("ref", "", "（工具同步不使用）")
	fs.Bool("no-prune", false, "（工具同步不使用）")
	cfgPath := fs.String("config", "", "配置文件（默认仓库 config 或 ~/.config/skills/config.toml）")
	dir := fs.String("dir", "", "工具安装目录（默认配置 [tools].dir）")
	dry := fs.Bool("dry-run", false, "只显示计划，不改文件")
	prune := fs.Bool("prune", false, "清理不在 lock 里的已装工具（默认不删）")
	jobsFlag := fs.Int("jobs", 0, "并发数（默认自动，1~9）")
	if !parseOrFail(fs, args) {
		return 2
	}
	rootDir, err := findRoot(defaultRoot(*root))
	if err != nil {
		return fail(err)
	}
	cfg, _, cerr := loadConfig(rootDir, *cfgPath)
	if cerr != nil {
		return fail(cerr)
	}
	units, uerr := loadToolsDir(rootDir)
	if uerr != nil {
		return fail(uerr)
	}
	override := *dir
	if override != "" {
		override = expandHome(override)
	}
	manifestDir := cfg.toolsDir()
	if override != "" {
		manifestDir = override
	}
	if len(units) == 0 {
		if *jsonOut {
			printJSON(struct {
				Root       string         `json:"root"`
				InstallDir string         `json:"install_dir"`
				Tools      []toolSyncItem `json:"tools"`
			}{rootDir, manifestDir, []toolSyncItem{}})
		} else {
			fmt.Println("tools.lock.d 中没有登记任何工具")
		}
		return 0
	}
	registerToolDrivers(cfg)
	if !*dry {
		flushPending(rootDir, *jsonOut)
	}
	machine := cfg.machineName()

	runOne := func(u Unit) toolSyncItem {
		item := toolSyncItem{ID: u.ID, Manager: u.Manager, Action: "installed"}
		failOne := func(err error) toolSyncItem {
			fmt.Fprintf(os.Stderr, "%s: %v\n", u.ID, err)
			item.Action = "error"
			item.Detail = err.Error()
			return item
		}
		if !unitMatchesMachine(u, machine) {
			item.Action = "skipped"
			item.Detail = "machines 不匹配"
			return item
		}
		u.Install.Dir = toolInstallDir(u, cfg, override)
		drv, derr := driverFor("tool", u.Manager)
		if derr != nil {
			return failOne(derr)
		}
		// artifacts 懒填充只对 release 有意义：lock 里没有当前平台的条目时，
		// 按锁定的 version 现解析（只读，不写锁）。npm/brew/self 不依赖 artifacts。
		if u.Manager == "release" {
			if _, ok := u.Artifacts[currentPlatform()]; !ok {
				resolved, rerr := drv.Resolve(u, u.Version)
				if rerr != nil {
					return failOne(rerr)
				}
				u = resolved
			}
		}
		p, perr := drv.Probe(u)
		if perr != nil {
			return failOne(perr)
		}
		pl, plerr := drv.Plan(u, p)
		if plerr != nil {
			return failOne(plerr)
		}
		item.From, item.To, item.Detail = pl.From, pl.To, pl.Reason
		if *dry {
			item.Action = "planned"
			return item
		}
		switch pl.Action {
		case ActionSkip:
			item.Action = "skipped"
			return item
		case ActionBlocked:
			// 被 brew/npm 托管或不可写：不替换文件，也不是错误
			item.Action = "blocked"
			return item
		}
		if err := drv.Apply(u, pl, ApplyOpts{DryRun: false, Backup: true}); err != nil {
			return failOne(err)
		}
		if err := drv.Verify(u); err != nil {
			return failOne(err)
		}
		switch pl.Action {
		case ActionInstall:
			item.Action = "installed"
		case ActionUpgrade:
			item.Action = "upgraded"
		case ActionDowngrade:
			item.Action = "downgraded"
		}
		return item
	}

	results := make([]toolSyncItem, len(units))
	if *dry {
		for i, u := range units {
			results[i] = runOne(u)
		}
	} else {
		jobs := resolveJobs(*jobsFlag, len(units))
		var wg sync.WaitGroup
		sem := make(chan struct{}, jobs)
		for i, u := range units {
			wg.Add(1)
			sem <- struct{}{}
			go func(i int, u Unit) {
				defer wg.Done()
				defer func() { <-sem }()
				results[i] = runOne(u)
			}(i, u)
		}
		wg.Wait()
	}
	failed := false
	for _, r := range results {
		if r.Action == "error" {
			failed = true
		}
	}

	// 记账：成功同步过的工具写入 .tools-manifest.json；--prune 才删除不在 lock 里的。
	pruned := []string{}
	if !*dry {
		m, had, merr := readToolsManifest(manifestDir)
		if merr != nil {
			return fail(merr)
		}
		if m == nil {
			m = &toolsManifest{Tools: map[string]string{}}
		}
		inLock := make(map[string]bool, len(units))
		for i, u := range units {
			inLock[u.ID] = true
			// manifest 只记录我们直接装进 tools 目录的工具；npm/brew/self 不归我们删除。
			if u.Manager != "release" {
				continue
			}
			if results[i].Action == "error" || results[i].Action == "blocked" || results[i].Action == "skipped" {
				continue
			}
			m.Tools[u.ID] = filepath.Join(toolInstallDir(u, cfg, override), u.Install.Cmd)
		}
		if *prune && had {
			for id, path := range m.Tools {
				if inLock[id] {
					continue
				}
				if rerr := os.Remove(path); rerr != nil && !os.IsNotExist(rerr) {
					fmt.Fprintf(os.Stderr, "%s: 清理失败: %v\n", id, rerr)
					failed = true
					continue
				}
				delete(m.Tools, id)
				pruned = append(pruned, id)
			}
		}
		if werr := writeToolsManifest(manifestDir, m); werr != nil {
			return fail(werr)
		}
	}

	if *jsonOut {
		printJSON(struct {
			Root       string         `json:"root"`
			InstallDir string         `json:"install_dir"`
			DryRun     bool           `json:"dry_run,omitempty"`
			Pruned     []string       `json:"pruned,omitempty"`
			Tools      []toolSyncItem `json:"tools"`
		}{rootDir, manifestDir, *dry, pruned, results})
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t动作\t从\t到")
		for _, r := range results {
			verb := r.Action
			if r.Action == "planned" {
				verb = "将" + r.Action
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.ID, verb, orDash(r.From), orDash(r.To))
		}
		_ = w.Flush()
		for _, r := range results {
			if r.Action == "blocked" || r.Action == "skipped" {
				fmt.Printf("%s: %s\n", r.ID, r.Detail)
			}
		}
		if len(pruned) > 0 {
			fmt.Printf("已清理 %d 个不在 lock 中的工具: %s\n", len(pruned), strings.Join(pruned, ", "))
		}
		if failed {
			fmt.Println("有工具同步失败，见上方错误")
		}
	}
	if failed {
		return 1
	}
	return 0
}
