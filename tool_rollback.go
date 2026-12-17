package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// cmdToolRollback 从集合仓库历史选出版本，经本机安装和持久记录后发布锁文件。
func cmdToolRollback(args []string) int {
	fs := flag.NewFlagSet("tool rollback", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag, refFlag := addRepositoryFlags(fs)
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	dir := fs.String("dir", "", "工具安装目录（默认用户配置 [tools].dir）")
	to := fs.String("to", "", "回滚到指定版本（默认上一版）")
	dry := fs.Bool("dry-run", false, "只显示将回滚到的版本，不改本机或集合仓库")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 1 {
		return fail(fmt.Errorf("用法: ces tool rollback <id> [--to V] [--dry-run]"))
	}
	id := strings.TrimSpace(fs.Arg(0))
	if !nameRe.MatchString(id) {
		return fail(fmt.Errorf("工具 id %q 不合法（小写字母、数字、连字符）", id))
	}

	ctx, err := loadManagedRepository(*repoFlag, *refFlag, *cfgPath)
	if err != nil {
		return fail(err)
	}
	store, err := ctx.pendingStore()
	if err != nil {
		return fail(err)
	}
	reportOtherPending(store, ctx.target)
	autopush := ctx.cfg.toolAutopush()
	if !*dry {
		if err := ctx.manager.ValidateWritable(ctx.target); err != nil {
			return fail(err)
		}
		if autopush {
			issues, ferr := flushPendingForTarget(ctx, store, false)
			if ferr != nil {
				return fail(ferr)
			}
			if issue := issues[id]; issue != nil {
				return fail(issue)
			}
			if rerr := ctx.refresh(); rerr != nil {
				return fail(rerr)
			}
		} else if rec, ok, gerr := store.Get(ctx.target.Repo, ctx.target.Ref, id); gerr != nil {
			return fail(gerr)
		} else if ok {
			return fail(fmt.Errorf("已有待发布版本 %s；当前未允许推送，先发布后再回滚", rec.Unit.Version))
		}
	}

	units, err := ctx.snapshot.LoadTools()
	if err != nil {
		return fail(err)
	}
	current := Unit{}
	foundCurrent := false
	for _, u := range units {
		if u.ID == id {
			current, foundCurrent = u, true
			break
		}
	}
	if !foundCurrent {
		return fail(fmt.Errorf("tools.lock.d 里没有 %q", id))
	}

	want := strings.TrimSpace(*to)
	if want != "" && want == current.Version {
		fmt.Printf("%s 已写入版本 %s，无需回滚\n", id, current.Version)
		return 0
	}
	history, err := ctx.snapshot.FileHistory(toolLockRelPath(id))
	if err != nil {
		return fail(err)
	}
	target := Unit{}
	found := false
	for _, sha := range history {
		body, ok, rerr := readCommitFile(ctx.snapshot.bareDir, sha, toolLockRelPath(id))
		if rerr != nil || !ok {
			continue
		}
		u, perr := parseUnit(body, sha+":"+toolLockRelPath(id))
		if perr != nil {
			continue
		}
		if want != "" {
			if u.Version == want {
				target, found = u, true
				break
			}
			continue
		}
		if u.Version != current.Version {
			target, found = u, true
			break
		}
	}
	if !found {
		if want != "" {
			return fail(fmt.Errorf("%s 的历史里没有版本 %s", id, want))
		}
		return fail(fmt.Errorf("%s 没有更早的不同版本可回滚", id))
	}
	if *dry {
		fmt.Printf("将回滚 %s: %s -> %s\n", id, current.Version, target.Version)
		return 0
	}

	registerToolDrivers(ctx.cfg)
	driver, err := driverFor("tool", target.Manager)
	if err != nil {
		return fail(err)
	}
	installUnit := target
	installUnit.Install.Dir = toolInstallDir(target, ctx.cfg, expandHome(strings.TrimSpace(*dir)))
	if installUnit.Manager == "release" {
		if _, ok := installUnit.Artifacts[currentPlatform()]; !ok {
			resolved, rerr := driver.Resolve(installUnit, installUnit.Version)
			if rerr != nil {
				return fail(rerr)
			}
			installUnit = resolved
			installUnit.Install.Dir = toolInstallDir(target, ctx.cfg, expandHome(strings.TrimSpace(*dir)))
		}
	}
	probe, err := driver.Probe(installUnit)
	if err != nil {
		return fail(err)
	}
	plan, err := driver.Plan(installUnit, probe)
	if err != nil {
		return fail(err)
	}
	if plan.Action == ActionBlocked {
		return fail(fmt.Errorf("无法回滚: %s", plan.Reason))
	}

	rec := pendingPublication{
		ID:         id,
		Repository: ctx.target.Repo,
		Ref:        ctx.target.Ref,
		BaseCommit: ctx.snapshot.Commit(),
		Stage:      pendingApplying,
		Unit:       target,
		InstallDir: installUnit.Install.Dir,
		From:       current.Version,
	}
	if err := store.Save(rec); err != nil {
		return fail(fmt.Errorf("保存待发布记录失败，尚未安装: %w", err))
	}
	if plan.Action != ActionSkip {
		if err := driver.Apply(installUnit, plan, ApplyOpts{Backup: true}); err != nil {
			_ = store.Remove(ctx.target.Repo, ctx.target.Ref, id)
			return fail(err)
		}
		if err := driver.Verify(installUnit); err != nil {
			if p, perr := driver.Probe(installUnit); perr == nil && p.Installed && p.Version == target.Version {
				rec.Stage = pendingInstalled
				_ = store.Save(rec)
				return fail(fmt.Errorf("回滚后校验失败，目标版本已安装但尚未发布: %w", err))
			}
			_ = store.Remove(ctx.target.Repo, ctx.target.Ref, id)
			return fail(err)
		}
	}
	rec.Stage = pendingInstalled
	if err := store.Save(rec); err != nil {
		return fail(fmt.Errorf("本机已回滚，但保存待发布状态失败: %w", err))
	}
	if autopush {
		if err := publishPending(ctx, store, rec, false); err != nil {
			return fail(err)
		}
	}
	fmt.Printf("已回滚 %s: %s -> %s\n", id, current.Version, target.Version)
	if !autopush {
		fmt.Printf("%s: 已保存待发布版本 %s，尚未发布到集合仓库\n", id, target.Version)
	}
	return 0
}
