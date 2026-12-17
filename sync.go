package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type syncItem struct {
	Name   string `json:"name"`
	Source string `json:"source"` // registry | builtin | vendor
	Action string `json:"action"` // installed | skipped | error
	Detail string `json:"detail,omitempty"`
}

// cmdSyncSkills 把技能锁部署到安装目录：默认读配置的集合仓库；显式 --root 时才读本地 checkout。
func cmdSyncSkills(args []string) int {
	return syncSkillsCommand(args, nil)
}

func syncSkillsWithRepository(ctx *managedRepository, args []string) int {
	return syncSkillsCommand(args, ctx)
}

func syncSkillsCommand(args []string, preset *managedRepository) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root, jsonOut := commonFlags(fs)
	repositoryFlag := fs.String("repository", "", "集合仓库 URL（默认用用户配置 [repository].repo）")
	from := fs.String("from", "", "--repository 的旧别名")
	ref := fs.String("ref", "", "远端 ref（默认配置值或 main）")
	dir := fs.String("dir", "", "安装目录（默认配置 [install].dir）")
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	only := fs.String("only", "all", "同步范围 all|skills|tools（由 cmdSync 分发）")
	_ = only
	dry := fs.Bool("dry-run", false, "只显示计划，不改文件")
	prune := fs.Bool("prune", true, "清理安装目录中已不在 lock 里的技能（默认开启）")
	noPrune := fs.Bool("no-prune", false, "关闭清理，保留 lock 之外的已装技能")
	jobsFlag := fs.Int("jobs", 0, "并发数（默认自动，1~9）")
	if !parseOrFail(fs, args) {
		return 2
	}

	localMode := strings.TrimSpace(*root) != ""
	var a *app
	var cfg config
	var rootDir string
	if localMode {
		userCfg, _, err := loadUserConfig(*cfgPath)
		if err != nil {
			return fail(err)
		}
		rootDir, err = findRoot(expandHome(*root))
		if err != nil {
			return fail(fmt.Errorf("--root %s: %w", *root, err))
		}
		a, err = newApp(rootDir, *cfgPath)
		if err != nil {
			return fail(err)
		}
		defer a.close()
		repoCfg, repoPath, cerr := loadConfig(a.root, "")
		if cerr != nil {
			return fail(cerr)
		}
		merged, warnings := mergeMachineConfig(userCfg, repoCfg, repoPath)
		cfg = merged
		for _, warning := range warnings {
			fmt.Fprintln(os.Stderr, "提示:", warning)
		}
	} else {
		repoOverride := strings.TrimSpace(*repositoryFlag)
		if *from != "" {
			if repoOverride != "" && repoOverride != *from {
				return fail(fmt.Errorf("--from 与 --repository 不能同时指定不同地址"))
			}
			repoOverride = *from
			if preset == nil {
				fmt.Fprintln(os.Stderr, "提示: --from 已弃用，请改用 --repository")
			}
		}
		ctx := preset
		if ctx == nil {
			var lerr error
			ctx, lerr = loadManagedRepository(repoOverride, *ref, *cfgPath)
			if lerr != nil {
				return fail(lerr)
			}
		}
		cfg = ctx.cfg
		rootDir = ""
		// The local git runner is only used to export skill trees from the resolved commit.
		g, gerr := newGitRunner()
		if gerr != nil {
			return fail(gerr)
		}
		return runSyncSkills(args, false, nil, ctx, g, cfg, *dir, *dry, *prune, *noPrune, *jobsFlag, *jsonOut, *root, *ref)
	}

	var g *gitRunner
	if a != nil {
		g = a.git
	} else {
		var gerr error
		g, gerr = newGitRunner()
		if gerr != nil {
			return fail(gerr)
		}
	}

	return runSyncSkills(args, false, a, nil, g, cfg, *dir, *dry, *prune, *noPrune, *jobsFlag, *jsonOut, rootDir, *ref)
}

func runSyncSkills(_ []string, _ bool, a *app, ctx *managedRepository, g *gitRunner, cfg config, dirFlag string, dry, prune, noPrune bool, jobsFlag int, jsonOut bool, workspace, refFlag string) int {
	remoteMode := ctx != nil
	repo, refVal, remoteCommit := "", "", ""
	if remoteMode {
		repo, refVal, remoteCommit = ctx.target.Repo, ctx.target.Ref, ctx.snapshot.Commit()
	}

	installDir := dirFlag
	if installDir == "" {
		installDir = cfg.installDir()
	}
	installDir = expandHome(installDir)

	temps := []string{}
	var tempsMu sync.Mutex
	defer func() {
		for _, d := range temps {
			_ = os.RemoveAll(d)
		}
	}()
	newTemp := func() (string, error) {
		d, terr := os.MkdirTemp("", "ces-")
		if terr != nil {
			return "", terr
		}
		tempsMu.Lock()
		temps = append(temps, d)
		tempsMu.Unlock()
		return d, nil
	}

	var plan []Entry
	if remoteMode {
		sha, _, lerr := g.lsRemote(repo, refVal)
		if lerr != nil {
			return fail(lerr)
		}
		remoteCommit = sha
		lock, perr := loadRemoteSkillLock(g, repo, sha, refVal)
		if perr != nil {
			return fail(perr)
		}
		plan = lock.Skills
	} else {
		plan = a.lock.Skills
	}

	drv := newSkillDriver(a, g, repo, remoteCommit, installDir, remoteMode, newTemp, plan)

	// 先亮出来源和安装目录：拉取/解包可能耗时几十秒，否则看起来像卡死。
	if !jsonOut {
		if remoteMode {
			fmt.Printf("同步来源: %s@%s (%s)\n", repo, refVal, shortSHA(remoteCommit))
		} else if a != nil {
			fmt.Printf("同步来源: 本地仓库 %s\n", a.root)
		}
		fmt.Printf("安装目录: %s\n", installDir)
	}

	if !dry {
		converted, cerr := drv.Prepare()
		if cerr != nil {
			return fail(cerr)
		}
		if converted && !jsonOut {
			fmt.Printf("安装目录: %s 已替换为真实目录\n", installDir)
		}
	} else if fi, lerr := os.Lstat(installDir); lerr == nil && fi.Mode()&os.ModeSymlink != 0 && !jsonOut {
		fmt.Printf("安装目录: %s 是软链，将删除软链并写真实目录\n", installDir)
	}

	jobs := resolveJobs(jobsFlag, len(plan))
	runOne := func(e Entry) syncItem {
		item := syncItem{Name: e.Name, Source: sourceOf(e), Action: "installed"}
		u := skillUnit(e, installDir)
		target := filepath.Join(installDir, e.Name)
		failOne := func(err error) syncItem {
			fmt.Fprintf(os.Stderr, "%s: %v\n", e.Name, err)
			item.Action = "error"
			item.Detail = err.Error()
			return item
		}
		p, err := drv.Probe(u)
		if err != nil {
			return failOne(err)
		}
		pl, err := drv.Plan(u, p)
		if err != nil {
			return failOne(err)
		}
		if dry {
			item.Action = "planned"
			item.Detail = pl.Reason
			if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
				item.Detail = "将删除软链并写入真实目录: " + target
			}
			return item
		}
		if err := drv.Apply(u, pl, ApplyOpts{DryRun: dry, Backup: true}); err != nil {
			return failOne(err)
		}
		if err := drv.Verify(u); err != nil {
			return failOne(err)
		}
		return item
	}

	results := make([]syncItem, len(plan))
	if dry {
		for i, e := range plan {
			results[i] = runOne(e)
		}
	} else {
		var wg sync.WaitGroup
		sem := make(chan struct{}, jobs)
		progress := 0
		for i, e := range plan {
			progress++
			wg.Add(1)
			sem <- struct{}{}
			if !jsonOut {
				fmt.Fprintf(os.Stderr, "[%d/%d] %s（%s）\n", progress, len(plan), e.Name, sourceOf(e))
			}
			go func(i int, e Entry) {
				defer wg.Done()
				defer func() { <-sem }()
				results[i] = runOne(e)
			}(i, e)
		}
		wg.Wait()
	}
	failed := false
	for _, r := range results {
		if r.Action == "error" {
			failed = true
		}
	}

	// 清理：只删“上次 sync 装过、本次 lock 已不再包含”的目录；
	// 没有本地记录时只安装，不删除任何东西。
	pruned := []string{}
	pruneEnabled := prune && !noPrune
	lockNames := make(map[string]bool, len(plan))
	for _, e := range plan {
		lockNames[e.Name] = true
	}
	managed, hadManifest, merr := readManifest(installDir)
	if merr != nil {
		return fail(merr)
	}
	preserveManifest := pruneEnabled && hadManifest && len(plan) == 0 && len(managed) > 0
	if pruneEnabled && hadManifest {
		if preserveManifest {
			if !jsonOut {
				fmt.Fprintln(os.Stderr, "提示: lock 中没有技能，跳过清理（避免误删安装目录）")
			}
		} else {
			for name := range managed {
				if lockNames[name] || !nameRe.MatchString(name) {
					continue
				}
				target := filepath.Join(installDir, name)
				if _, lerr := os.Lstat(target); lerr != nil {
					if os.IsNotExist(lerr) {
						continue
					}
					return fail(lerr)
				}
				if dry {
					pruned = append(pruned, name)
					if !jsonOut {
						fmt.Printf("%s: 将清理（不在 lock 中）\n", name)
					}
					continue
				}
				if rerr := os.RemoveAll(target); rerr != nil {
					fmt.Fprintf(os.Stderr, "%s: 清理失败: %v\n", name, rerr)
					failed = true
					continue
				}
				pruned = append(pruned, name)
				if !jsonOut {
					fmt.Printf("%s: 已清理（不在 lock 中）\n", name)
				}
			}
			sort.Strings(pruned)
		}
	}
	if !dry && !preserveManifest {
		names := make([]string, 0, len(plan))
		for _, e := range plan {
			names = append(names, e.Name)
		}
		if werr := writeManifest(installDir, names); werr != nil {
			return fail(werr)
		}
	}

	if jsonOut {
		printJSON(struct {
			Mode       string     `json:"mode"` // local | remote
			Repo       string     `json:"repo,omitempty"`
			Ref        string     `json:"ref,omitempty"`
			Commit     string     `json:"commit,omitempty"`
			InstallDir string     `json:"install_dir"`
			DryRun     bool       `json:"dry_run,omitempty"`
			Pruned     []string   `json:"pruned,omitempty"`
			Skills     []syncItem `json:"skills"`
		}{syncMode(remoteMode), repo, refVal, remoteCommit, installDir, dry, pruned, results})
	} else {
		installed := 0
		for _, r := range results {
			switch r.Action {
			case "planned":
				fmt.Printf("%s: 将安装（%s）%s\n", r.Name, r.Source, r.Detail)
			case "error":
				fmt.Printf("%s: 失败 %s\n", r.Name, r.Detail)
			default:
				installed++
			}
		}
		if !dry {
			if installed > 0 {
				fmt.Printf("已安装 %d 个技能，安装目录 %s\n", installed, installDir)
			}
			if len(pruned) > 0 {
				fmt.Printf("已清理 %d 个不在 lock 中的技能: %s\n", len(pruned), strings.Join(pruned, ", "))
			}
			if failed {
				fmt.Printf("失败 %d 个，见上方错误；修好后重跑 ces sync\n", len(results)-installed)
			}
		} else if len(pruned) > 0 {
			fmt.Printf("将清理 %d 个不在 lock 中的技能: %s\n", len(pruned), strings.Join(pruned, ", "))
		}
	}
	if failed {
		return 1
	}
	return 0
}

func syncMode(remote bool) string {
	if remote {
		return "remote"
	}
	return "local"
}

func sourceOf(e Entry) string {
	switch {
	case e.remote():
		return "registry"
	case e.builtin():
		return "builtin"
	default:
		return "vendor"
	}
}
