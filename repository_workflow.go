package main

import (
	"errors"
	"fmt"
	"os"
)

type managedRepository struct {
	manager  *repositoryManager
	target   repositoryTarget
	userCfg  config
	cfg      config
	cfgPath  string
	snapshot *repositorySnapshot
}

func loadManagedRepository(repoOverride, refOverride, cfgPath string) (*managedRepository, error) {
	userCfg, userPath, err := loadUserConfig(cfgPath)
	if err != nil {
		return nil, err
	}
	target, err := repositoryTargetFor(userCfg, repoOverride, refOverride, userPath)
	if err != nil {
		return nil, err
	}
	target.Repo = normalizeRepositoryURL(target.Repo)
	manager, err := newRepositoryManager()
	if err != nil {
		return nil, err
	}
	ctx := &managedRepository{manager: manager, target: target, userCfg: userCfg, cfgPath: userPath}
	if err := ctx.refresh(); err != nil {
		return nil, err
	}
	return ctx, nil
}

func (c *managedRepository) refresh() error {
	snapshot, err := c.manager.Snapshot(c.target)
	if err != nil {
		return err
	}
	repoCfg, err := snapshot.LoadConfig()
	if err != nil {
		return err
	}
	source := c.target.Repo + "@" + shortSHA(snapshot.Commit()) + ":" + configRelPath
	cfg, warnings := mergeMachineConfig(c.userCfg, repoCfg, source)
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "提示:", warning)
	}
	c.snapshot = snapshot
	c.cfg = cfg
	return nil
}

func (c *managedRepository) pendingStore() (*pendingStore, error) {
	return newPendingStore()
}

func publishPending(ctx *managedRepository, store *pendingStore, rec pendingPublication, quiet bool) error {
	if normalizeRepositoryURL(rec.Repository) != ctx.target.Repo || rec.Ref != ctx.target.Ref {
		return fmt.Errorf("待发布记录属于 %s@%s，不是当前集合仓库 %s@%s", rec.Repository, rec.Ref, ctx.target.Repo, ctx.target.Ref)
	}
	if err := validateUnit(rec.Unit); err != nil {
		return fmt.Errorf("待发布记录无效: %w", err)
	}
	registerToolDrivers(ctx.cfg)
	drv, err := driverFor("tool", rec.Unit.Manager)
	if err != nil {
		return err
	}
	local := rec.Unit
	local.Install.Dir = rec.InstallDir
	if local.Install.Dir == "" {
		local.Install.Dir = toolInstallDir(local, ctx.cfg, "")
	}
	probe := Probe{}
	if rec.Executable != "" {
		probe.Path = rec.Executable
		probe.Manager = rec.Unit.Manager
		if _, statErr := os.Stat(rec.Executable); statErr == nil {
			probe.Installed = true
			probe.Version = probeVersion(rec.Executable)
		}
	} else {
		probe, err = drv.Probe(local)
		if err != nil {
			rec.Attempts++
			rec.LastError = err.Error()
			_ = store.Save(rec)
			return err
		}
	}
	if !probe.Installed || probe.Version != rec.Unit.Version {
		actual := probe.Version
		if !probe.Installed {
			actual = "未安装"
		}
		err := fmt.Errorf("本机版本是 %s，不是待发布版本 %s；不会发布过期的待发布记录", actual, rec.Unit.Version)
		rec.Attempts++
		rec.LastError = err.Error()
		_ = store.Save(rec)
		return err
	}
	desired, err := marshalUnit(rec.Unit)
	if err != nil {
		return err
	}
	message := fmt.Sprintf("chore(tools): bump %s %s -> %s", rec.ID, orNone(rec.From), rec.Unit.Version)
	already, err := ctx.manager.PublishFile(ctx.target, rec.BaseCommit, toolLockRelPath(rec.ID), desired, func(body []byte) bool {
		current, perr := parseUnit(body, toolLockRelPath(rec.ID))
		return perr == nil && sameUnitContent(current, rec.Unit)
	}, message)
	if err != nil {
		rec.Attempts++
		rec.LastError = err.Error()
		rec.Conflict = errors.Is(err, errRepositoryConflict)
		_ = store.Save(rec)
		return err
	}
	if err := store.Remove(rec.Repository, rec.Ref, rec.ID); err != nil {
		return err
	}
	if !quiet {
		if already {
			fmt.Printf("%s: 远端已是待发布版本 %s\n", rec.ID, rec.Unit.Version)
		} else {
			fmt.Printf("%s: 待发布版本 %s 已推送\n", rec.ID, rec.Unit.Version)
		}
	}
	return nil
}

func reportOtherPending(store *pendingStore, target repositoryTarget) {
	records, err := store.List()
	if err != nil {
		return
	}
	for _, rec := range records {
		if normalizeRepositoryURL(rec.Repository) == target.Repo && rec.Ref == target.Ref {
			continue
		}
		fmt.Fprintf(os.Stderr, "提示: %s 的待发布记录属于 %s@%s，不是当前集合仓库 %s@%s；记录已保留\n",
			rec.ID, rec.Repository, rec.Ref, target.Repo, target.Ref)
	}
}

func flushPendingForTarget(ctx *managedRepository, store *pendingStore, quiet bool) (map[string]error, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	issues := map[string]error{}
	for _, rec := range records {
		if normalizeRepositoryURL(rec.Repository) != ctx.target.Repo || rec.Ref != ctx.target.Ref {
			continue
		}
		if err := publishPending(ctx, store, rec, quiet); err != nil {
			issues[rec.ID] = err
			if !quiet {
				fmt.Fprintf(os.Stderr, "%s: 待发布记录尚未处理: %v\n", rec.ID, err)
			}
		}
	}
	return issues, nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
