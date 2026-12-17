package main

import (
	"flag"
	"fmt"
	"os"
	"sync"
	"text/tabwriter"
)

// toolUpgradeItem 是一个工具 upgrade 的结果。
type toolUpgradeItem struct {
	ID     string `json:"id"`
	Action string `json:"action"` // upgraded | installed | skipped | blocked | planned | error
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func addRepositoryFlags(fs *flag.FlagSet) (repo, ref *string) {
	repo = fs.String("repository", "", "集合仓库 URL（默认用用户配置 [repository].repo）")
	ref = fs.String("ref", "", "集合仓库分支（默认用用户配置 [repository].ref）")
	return repo, ref
}

// cmdToolUpgrade：读集合仓库锁 → Resolve/Plan → 本机安装 → 持久记录 → commit/push。
func cmdToolUpgrade(args []string) int {
	fs := flag.NewFlagSet("tool upgrade", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag, refFlag := addRepositoryFlags(fs)
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	dir := fs.String("dir", "", "安装目录（默认用户配置 [tools].dir）")
	toVersion := fs.String("version", "", "升级到指定版本（默认最新）")
	noPush := fs.Bool("no-push", false, "保存待发布记录，不推送")
	dry := fs.Bool("dry-run", false, "只显示计划，不改本机或集合仓库")
	jobsFlag := fs.Int("jobs", 0, "并发数（默认自动，1~9）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if !parseOrFail(fs, args) {
		return 2
	}

	ctx, err := loadManagedRepository(*repoFlag, *refFlag, *cfgPath)
	if err != nil {
		return fail(err)
	}
	if !*dry {
		if err := ctx.manager.ValidateWritable(ctx.target); err != nil {
			return fail(err)
		}
	}
	registerToolDrivers(ctx.cfg)
	store, err := ctx.pendingStore()
	if err != nil {
		return fail(err)
	}
	reportOtherPending(store, ctx.target)
	autopush := ctx.cfg.toolAutopush() && !*noPush
	pendingIssues := map[string]error{}
	if !*dry && autopush {
		pendingIssues, err = flushPendingForTarget(ctx, store, *jsonOut)
		if err != nil {
			return fail(err)
		}
		if err := ctx.refresh(); err != nil {
			return fail(err)
		}
	}
	units, err := ctx.snapshot.LoadTools()
	if err != nil {
		return fail(err)
	}
	pending, err := pendingForTarget(store, ctx.target)
	if err != nil {
		return fail(err)
	}
	selected, err := selectToolUnits(units, fs.Args())
	if err != nil {
		return fail(err)
	}
	if len(selected) == 0 {
		fmt.Println("tools.lock.d 中没有登记任何工具")
		return 0
	}

	override := *dir
	if override != "" {
		override = expandHome(override)
	}
	items := make([]toolUpgradeItem, len(selected))
	runOne := func(u Unit) toolUpgradeItem {
		if issue := pendingIssues[u.ID]; issue != nil {
			return toolUpgradeItem{ID: u.ID, Action: "error", Detail: issue.Error()}
		}
		if rec, ok := pending[u.ID]; ok && !*dry && !autopush {
			return toolUpgradeItem{ID: u.ID, Action: "error", Detail: fmt.Sprintf("已有待发布版本 %s；当前未允许推送，先发布后再升级", rec.Unit.Version)}
		}
		item, uerr := upgradeOneManaged(ctx, store, u, *toVersion, override, *dry, autopush)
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
			Repository string            `json:"repository"`
			Ref        string            `json:"ref"`
			Tools      []toolUpgradeItem `json:"tools"`
		}{ctx.target.Repo, ctx.target.Ref, items})
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t动作\t从\t到")
		for _, it := range items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", it.ID, it.Action, orDash(it.From), orDash(it.To))
		}
		_ = w.Flush()
		for _, it := range items {
			if it.Detail != "" {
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

func selectToolUnits(units []Unit, names []string) ([]Unit, error) {
	if len(names) == 0 {
		return units, nil
	}
	byID := make(map[string]Unit, len(units))
	for _, u := range units {
		byID[u.ID] = u
	}
	selected := make([]Unit, 0, len(names))
	for _, name := range names {
		u, ok := byID[name]
		if !ok {
			return nil, fmt.Errorf("tools.lock.d 里没有 %q", name)
		}
		selected = append(selected, u)
	}
	return selected, nil
}

func upgradeOneManaged(ctx *managedRepository, store *pendingStore, u Unit, want, overrideDir string, dry, autopush bool) (toolUpgradeItem, error) {
	item := toolUpgradeItem{ID: u.ID, Action: "upgraded"}
	drv, err := driverFor("tool", u.Manager)
	if err != nil {
		return item, err
	}
	local := u
	local.Install.Dir = toolInstallDir(u, ctx.cfg, overrideDir)
	resolved, probe, err := resolveAndProbeTool(drv, u, local, want)
	if err != nil {
		return item, err
	}
	item.From, item.To = probe.Version, resolved.Version
	if probe.Installed && probe.Version != "" && compareVersion(probe.Version, resolved.Version) >= 0 {
		item.Action = ActionSkip
		item.Detail = "已不低于目标版本（upgrade 只升不降）"
		if rec, ok, getErr := store.Get(ctx.target.Repo, ctx.target.Ref, u.ID); getErr == nil && ok && rec.Unit.Version != "" {
			item.Detail = fmt.Sprintf("本机已是 %s，但待发布版本 %s 尚未进入集合仓库", probe.Version, rec.Unit.Version)
		}
		return item, nil
	}
	local = resolved
	local.Install.Dir = toolInstallDir(resolved, ctx.cfg, overrideDir)
	plan, err := drv.Plan(local, probe)
	if err != nil {
		return item, err
	}
	if plan.Action == ActionBlocked {
		item.Action = ActionBlocked
		item.Detail = plan.Reason
		return item, nil
	}
	if dry {
		item.Action = "planned"
		item.Detail = plan.Reason
		return item, nil
	}

	resolved.UpdatedBy = ctx.cfg.machineName()
	resolved.UpdatedAt = nowUTC()
	rec := pendingPublication{
		ID:         u.ID,
		Repository: ctx.target.Repo,
		Ref:        ctx.target.Ref,
		BaseCommit: ctx.snapshot.Commit(),
		Stage:      pendingApplying,
		Unit:       resolved,
		InstallDir: local.Install.Dir,
		From:       item.From,
	}
	if err := store.Save(rec); err != nil {
		return item, fmt.Errorf("保存待发布记录失败，尚未安装: %w", err)
	}
	if err := drv.Apply(local, plan, ApplyOpts{Backup: true}); err != nil {
		_ = store.Remove(ctx.target.Repo, ctx.target.Ref, u.ID)
		return item, err
	}
	if err := drv.Verify(local); err != nil {
		if p, perr := drv.Probe(local); perr == nil && p.Installed && p.Version == resolved.Version {
			rec.Stage = pendingInstalled
			_ = store.Save(rec)
			return item, fmt.Errorf("升级后校验失败，目标版本已安装但尚未发布: %w", err)
		}
		_ = store.Remove(ctx.target.Repo, ctx.target.Ref, u.ID)
		return item, err
	}
	rec.Stage = pendingInstalled
	if err := store.Save(rec); err != nil {
		return item, fmt.Errorf("本机已升级，但保存待发布状态失败: %w", err)
	}
	if item.From == "" {
		item.From = "none"
	}
	item.Action = "upgraded"
	if !probe.Installed {
		item.Action = "installed"
	}
	if !autopush {
		item.Detail = "已升级，仅本机生效；尚未发布到集合仓库"
		return item, nil
	}
	if err := publishPending(ctx, store, rec, false); err != nil {
		return item, err
	}
	return item, nil
}

func resolveAndProbeTool(drv Driver, target, local Unit, want string) (Unit, Probe, error) {
	var (
		resolved Unit
		probe    Probe
		rerr     error
		perr     error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		resolved, rerr = drv.Resolve(target, want)
	}()
	go func() {
		defer wg.Done()
		probe, perr = drv.Probe(local)
	}()
	wg.Wait()
	if rerr != nil {
		return Unit{}, Probe{}, rerr
	}
	if perr != nil {
		return Unit{}, Probe{}, perr
	}
	return resolved, probe, nil
}
