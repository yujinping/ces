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

type toolSyncRun struct {
	units       []Unit
	cfg         config
	repository  string
	ref         string
	commit      string
	workspace   string
	pending     map[string]pendingPublication
	cfgOverride string
	directory   string
	dry         bool
	prune       bool
	jobs        int
	jsonOut     bool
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
		return expandHome(override)
	case u.Install.Dir != "":
		return expandHome(u.Install.Dir)
	default:
		return cfg.toolsDir()
	}
}

func cmdToolSync(args []string) int {
	return toolSyncCommand(args, "", nil)
}

// cmdToolSyncWorkspace is only reached from `sync --root DIR`; the public tool sync
// command does not accept --root.
func cmdToolSyncWorkspace(root string, args []string) int {
	return toolSyncCommand(stripFlagValue(args, "root"), root, nil)
}

func toolSyncWithRepository(ctx *managedRepository, args []string) int {
	return toolSyncCommand(args, "", ctx)
}

func toolSyncCommand(args []string, workspace string, preset *managedRepository) int {
	fs := flag.NewFlagSet("tool sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag, refFlag := addRepositoryFlags(fs)
	fs.String("only", "tools", "同步范围（与 ces sync 共用，忽略）")
	fromFlag := fs.String("from", "", "集合仓库 URL 的旧别名")
	fs.Bool("no-prune", false, "（ces sync 共用参数，忽略）")
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	dir := fs.String("dir", "", "工具安装目录（默认用户配置 [tools].dir）")
	dry := fs.Bool("dry-run", false, "只显示计划，不改文件")
	prune := fs.Bool("prune", false, "清理不在锁里的已装工具（默认不删）")
	jobsFlag := fs.Int("jobs", 0, "并发数（默认自动，1~9）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if !parseOrFail(fs, args) {
		return 2
	}
	repoOverride := *repoFlag
	if repoOverride == "" {
		repoOverride = *fromFlag
	}
	if workspace == "" && preset == nil && *fromFlag != "" && *repoFlag != "" && *fromFlag != *repoFlag {
		return fail(fmt.Errorf("--from 与 --repository 不能同时指定不同地址"))
	}
	if workspace == "" && preset == nil && *fromFlag != "" {
		fmt.Fprintln(os.Stderr, "提示: --from 已弃用，请改用 --repository")
	}

	run := toolSyncRun{dry: *dry, prune: *prune, jobs: *jobsFlag, jsonOut: *jsonOut, directory: expandHome(strings.TrimSpace(*dir))}
	if workspace != "" {
		userCfg, userPath, err := loadUserConfig(*cfgPath)
		if err != nil {
			return fail(err)
		}
		repoCfg, repoPath, err := loadConfig(workspace, "")
		if err != nil {
			return fail(err)
		}
		merged, warnings := mergeMachineConfig(userCfg, repoCfg, repoPath)
		run.cfg = merged
		for _, warning := range warnings {
			fmt.Fprintln(os.Stderr, "提示:", warning)
		}
		run.units, err = loadToolsDir(workspace)
		if err != nil {
			return fail(err)
		}
		run.workspace = workspace
		run.cfgOverride = userPath
	} else {
		ctx := preset
		if ctx == nil {
			var err error
			ctx, err = loadManagedRepository(repoOverride, *refFlag, *cfgPath)
			if err != nil {
				return fail(err)
			}
		}
		store, err := ctx.pendingStore()
		if err != nil {
			return fail(err)
		}
		reportOtherPending(store, ctx.target)
		if !*dry {
			if _, err := flushPendingForTarget(ctx, store, *jsonOut); err != nil {
				return fail(err)
			}
			if err := ctx.refresh(); err != nil {
				return fail(err)
			}
		}
		run.cfg = ctx.cfg
		run.repository = ctx.target.Repo
		run.ref = ctx.target.Ref
		run.commit = ctx.snapshot.Commit()
		run.pending, err = pendingForTarget(store, ctx.target)
		if err != nil {
			return fail(err)
		}
		run.units, err = ctx.snapshot.LoadTools()
		if err != nil {
			return fail(err)
		}
		if len(run.pending) > 0 && *dry {
			for id, rec := range run.pending {
				fmt.Fprintf(os.Stderr, "%s: 本机有待发布版本 %s，dry-run 不会发布或降级\n", id, rec.Unit.Version)
			}
		}
	}
	return runToolSync(run)
}

func pendingForTarget(store *pendingStore, target repositoryTarget) (map[string]pendingPublication, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	out := map[string]pendingPublication{}
	for _, rec := range records {
		if normalizeRepositoryURL(rec.Repository) == target.Repo && rec.Ref == target.Ref {
			out[rec.ID] = rec
		}
	}
	return out, nil
}

func runToolSync(run toolSyncRun) int {
	registerToolDrivers(run.cfg)
	manifestDir := run.cfg.toolsDir()
	if run.directory != "" {
		manifestDir = run.directory
	}
	if len(run.units) == 0 {
		if run.jsonOut {
			printToolSyncJSON(run, manifestDir, nil, nil)
		} else {
			fmt.Println("tools.lock.d 中没有登记任何工具")
		}
		return 0
	}
	machine := run.cfg.machineName()
	runOne := func(u Unit) toolSyncItem {
		item := toolSyncItem{ID: u.ID, Manager: u.Manager, Action: "installed"}
		failOne := func(err error) toolSyncItem {
			fmt.Fprintf(os.Stderr, "%s: %v\n", u.ID, err)
			item.Action = "error"
			item.Detail = err.Error()
			return item
		}
		if rec, ok := run.pending[u.ID]; ok {
			return failOne(fmt.Errorf("待发布版本 %s 尚未进入集合仓库；先解决发布，不会把它降级", rec.Unit.Version))
		}
		if !unitMatchesMachine(u, machine) {
			item.Action = "skipped"
			item.Detail = "machines 不匹配"
			return item
		}
		local := u
		local.Install.Dir = toolInstallDir(u, run.cfg, run.directory)
		drv, derr := driverFor("tool", u.Manager)
		if derr != nil {
			return failOne(derr)
		}
		if local.Manager == "release" {
			if _, ok := local.Artifacts[currentPlatform()]; !ok {
				resolved, rerr := drv.Resolve(local, local.Version)
				if rerr != nil {
					return failOne(rerr)
				}
				local = resolved
				local.Install.Dir = toolInstallDir(u, run.cfg, run.directory)
			}
		}
		probe, perr := drv.Probe(local)
		if perr != nil {
			return failOne(perr)
		}
		plan, plerr := drv.Plan(local, probe)
		if plerr != nil {
			return failOne(plerr)
		}
		item.From, item.To, item.Detail = plan.From, plan.To, plan.Reason
		if run.dry {
			item.Action = "planned"
			return item
		}
		switch plan.Action {
		case ActionSkip:
			item.Action = "skipped"
			return item
		case ActionBlocked:
			item.Action = "blocked"
			return item
		}
		if err := drv.Apply(local, plan, ApplyOpts{Backup: true}); err != nil {
			return failOne(err)
		}
		if err := drv.Verify(local); err != nil {
			return failOne(err)
		}
		switch plan.Action {
		case ActionInstall:
			item.Action = "installed"
		case ActionUpgrade:
			item.Action = "upgraded"
		case ActionDowngrade:
			item.Action = "downgraded"
		}
		return item
	}

	results := make([]toolSyncItem, len(run.units))
	if run.dry {
		for i, u := range run.units {
			results[i] = runOne(u)
		}
	} else {
		jobs := resolveJobs(run.jobs, len(run.units))
		var wg sync.WaitGroup
		sem := make(chan struct{}, jobs)
		for i, u := range run.units {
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
	for _, result := range results {
		if result.Action == "error" {
			failed = true
		}
	}

	pruned := []string{}
	if !run.dry {
		manifest, had, merr := readToolsManifest(manifestDir)
		if merr != nil {
			return fail(merr)
		}
		if manifest == nil {
			manifest = &toolsManifest{Tools: map[string]string{}}
		}
		inLock := map[string]bool{}
		for i, u := range run.units {
			inLock[u.ID] = true
			if u.Manager != "release" {
				continue
			}
			if results[i].Action == "error" || results[i].Action == "blocked" || results[i].Action == "skipped" {
				continue
			}
			manifest.Tools[u.ID] = filepath.Join(toolInstallDir(u, run.cfg, run.directory), u.Install.Cmd)
		}
		if run.prune && had {
			for id, installed := range manifest.Tools {
				if inLock[id] {
					continue
				}
				if err := os.Remove(installed); err != nil && !os.IsNotExist(err) {
					fmt.Fprintf(os.Stderr, "%s: 清理失败: %v\n", id, err)
					failed = true
					continue
				}
				delete(manifest.Tools, id)
				pruned = append(pruned, id)
			}
		}
		if err := writeToolsManifest(manifestDir, manifest); err != nil {
			return fail(err)
		}
	}

	if run.jsonOut {
		printToolSyncJSON(run, manifestDir, results, pruned)
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t动作\t从\t到")
		for _, result := range results {
			verb := result.Action
			if result.Action == "planned" {
				verb = "将" + result.Action
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", result.ID, verb, orDash(result.From), orDash(result.To))
		}
		_ = w.Flush()
		for _, result := range results {
			if result.Action == "blocked" || result.Action == "skipped" || result.Action == "error" {
				fmt.Printf("%s: %s\n", result.ID, result.Detail)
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

func printToolSyncJSON(run toolSyncRun, installDir string, results []toolSyncItem, pruned []string) {
	printJSON(struct {
		Repository string         `json:"repository,omitempty"`
		Ref        string         `json:"ref,omitempty"`
		Commit     string         `json:"commit,omitempty"`
		Workspace  string         `json:"workspace,omitempty"`
		Root       string         `json:"root,omitempty"`
		InstallDir string         `json:"install_dir"`
		DryRun     bool           `json:"dry_run,omitempty"`
		Pruned     []string       `json:"pruned,omitempty"`
		Tools      []toolSyncItem `json:"tools"`
	}{run.repository, run.ref, run.commit, run.workspace, run.workspace, installDir, run.dry, pruned, results})
}

func stripFlagValue(args []string, name string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--"+name || arg == "-"+name {
			i++
			continue
		}
		if strings.HasPrefix(arg, "--"+name+"=") || strings.HasPrefix(arg, "-"+name+"=") {
			continue
		}
		out = append(out, arg)
	}
	return out
}
