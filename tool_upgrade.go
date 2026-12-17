package main

import (
	"flag"
	"fmt"
	"os"
	"sync"
	"text/tabwriter"
)

// toolUpgradeGitMu 让同一仓库里的「写锁 → pull/commit/push」串行：
// 安装可以并发，但 git 的 index/HEAD 不能并发（会撞 index.lock）。
var toolUpgradeGitMu sync.Mutex

// toolUpgradeItem 是一个工具 upgrade 的结果。
type toolUpgradeItem struct {
	ID     string `json:"id"`
	Action string `json:"action"` // upgraded | installed | skipped | blocked | planned | error
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// cmdToolUpgrade：Resolve(latest) → Plan（只升不降）→ Apply → Verify → 写 tools.lock.d → commit → push。
func cmdToolUpgrade(args []string) int {
	fs := flag.NewFlagSet("tool upgrade", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root, jsonOut := commonFlags(fs)
	cfgPath := fs.String("config", "", "配置文件（默认仓库 config 或 ~/.config/skills/config.toml）")
	dir := fs.String("dir", "", "安装目录（默认配置 [tools].dir）")
	toVersion := fs.String("version", "", "升级到指定版本（默认最新）")
	noPush := fs.Bool("no-push", false, "只本地提交，不推送")
	dry := fs.Bool("dry-run", false, "只显示计划，不改文件、不提交")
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
	selected := units
	if fs.NArg() > 0 {
		byID := map[string]Unit{}
		for _, u := range units {
			byID[u.ID] = u
		}
		selected = nil
		for _, id := range fs.Args() {
			u, ok := byID[id]
			if !ok {
				return fail(fmt.Errorf("tools.lock.d 里没有 %q", id))
			}
			selected = append(selected, u)
		}
	}
	if len(selected) == 0 {
		fmt.Println("tools.lock.d 中没有登记任何工具")
		return 0
	}
	registerToolDrivers(cfg)
	if !*dry {
		flushPending(rootDir, *jsonOut)
	}
	override := *dir
	if override != "" {
		override = expandHome(override)
	}
	autopush := cfg.toolAutopush() && !*noPush

	items := make([]toolUpgradeItem, len(selected))
	runOne := func(u Unit) toolUpgradeItem {
		item, uerr := upgradeOne(rootDir, cfg, override, u, *toVersion, *dry, autopush)
		if uerr != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", u.ID, uerr)
			item.ID = u.ID
			item.Action = "error"
			item.Detail = uerr.Error()
		}
		return item
	}
	jobs := resolveJobs(*jobsFlag, len(selected))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	for i, u := range selected {
		wg.Add(1)
		sem <- struct{}{}
		if !*jsonOut {
			fmt.Fprintf(os.Stderr, "[%d/%d] %s（%s）\n", i+1, len(selected), u.ID, u.Manager)
		}
		go func(i int, u Unit) {
			defer wg.Done()
			defer func() { <-sem }()
			items[i] = runOne(u)
		}(i, u)
	}
	wg.Wait()
	failed := false
	for _, it := range items {
		if it.Action == "error" {
			failed = true
		}
	}
	if *jsonOut {
		printJSON(struct {
			Root  string            `json:"root"`
			Tools []toolUpgradeItem `json:"tools"`
		}{rootDir, items})
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t动作\t从\t到")
		for _, it := range items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", it.ID, it.Action, orDash(it.From), orDash(it.To))
		}
		_ = w.Flush()
		for _, it := range items {
			if it.Detail != "" && (it.Action == "skipped" || it.Action == "blocked") {
				fmt.Printf("%s: %s\n", it.ID, it.Detail)
			}
		}
		if failed {
			fmt.Println("有工具升级失败，见上方错误")
		}
	}
	if failed {
		return 1
	}
	return 0
}

func upgradeOne(rootDir string, cfg config, overrideDir string, u Unit, want string, dry, autopush bool) (toolUpgradeItem, error) {
	item := toolUpgradeItem{ID: u.ID, Action: "upgraded"}
	u.Install.Dir = toolInstallDir(u, cfg, overrideDir)
	drv, derr := driverFor("tool", u.Manager)
	if derr != nil {
		return item, derr
	}
	// Resolve 走网络、Probe 只读本机，互不依赖：并发跑，少等一轮。
	var (
		resolved Unit
		p        Probe
		rerr     error
		perr     error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		resolved, rerr = drv.Resolve(u, want)
	}()
	go func() {
		defer wg.Done()
		p, perr = drv.Probe(u)
	}()
	wg.Wait()
	if rerr != nil {
		return item, rerr
	}
	if perr != nil {
		return item, perr
	}
	item.From, item.To = p.Version, resolved.Version
	// 只升不降：当前版本已不低于目标版本就跳过。
	if p.Installed && p.Version != "" && compareVersion(p.Version, resolved.Version) >= 0 {
		item.Action = ActionSkip
		item.Detail = "已不低于目标版本（upgrade 只升不降）"
		return item, nil
	}
	pl, plerr := drv.Plan(resolved, p)
	if plerr != nil {
		return item, plerr
	}
	if pl.Action == ActionBlocked {
		item.Action = ActionBlocked
		item.Detail = pl.Reason
		return item, nil
	}
	if dry {
		item.Action = "planned"
		item.Detail = pl.Reason
		return item, nil
	}
	if aerr := drv.Apply(resolved, pl, ApplyOpts{Backup: true}); aerr != nil {
		return item, aerr
	}
	if verr := drv.Verify(resolved); verr != nil {
		return item, verr
	}
	// 写锁
	resolved.UpdatedBy = cfg.machineName()
	resolved.UpdatedAt = nowUTC()
	toolUpgradeGitMu.Lock()
	defer toolUpgradeGitMu.Unlock()
	if serr := saveUnit(rootDir, resolved); serr != nil {
		return item, serr
	}
	if item.From == "" {
		item.From = "none"
	}
	item.Action = "upgraded"
	if !p.Installed {
		item.Action = "installed"
	}
	msg := fmt.Sprintf("chore(tools): bump %s %s -> %s", u.ID, item.From, item.To)
	relPath := toolLockRelPath(u.ID)
	if !autopush {
		if cerr := gitCommitPaths(rootDir, []string{relPath}, msg); cerr != nil {
			return item, fmt.Errorf("提交失败: %v", cerr)
		}
		return item, nil
	}
	if perr := pullRebase(rootDir); perr != nil {
		return item, fmt.Errorf("拉取远端失败（本地已安装，锁文件已写但未提交）: %v", perr)
	}
	if cerr := gitCommitPaths(rootDir, []string{relPath}, msg); cerr != nil {
		return item, fmt.Errorf("提交失败: %v", cerr)
	}
	if perr := gitPush(rootDir); perr != nil {
		_ = writePending(rootDir, pendingPush{ID: u.ID})
		return item, fmt.Errorf("push 失败（提交已留在本地，下次 sync/upgrade 自动重试）: %v", perr)
	}
	return item, nil
}
