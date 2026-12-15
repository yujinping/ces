package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// skillDriver 把"技能同步"实现成 Driver：lock 条目 → 安装目录里的真实目录。
// 行为与 v0.3.0 的 sync 完全一致：来源物化（registry/builtin/vendor）、
// 树哈希校验、整目录原子替换、安装根去软链。
type skillDriver struct {
	app        *app // 本地仓库模式；远端消费模式下为 nil
	git        *gitRunner
	repo       string // 远端模式：仓库 URL
	commit     string // 远端模式：lock 所在提交
	installDir string
	remoteMode bool
	newTemp    func() (string, error)
	entries    map[string]Entry // 本次计划的条目，按 id 索引
}

func newSkillDriver(a *app, g *gitRunner, repo, commit, installDir string, remoteMode bool, newTemp func() (string, error), plan []Entry) *skillDriver {
	entries := make(map[string]Entry, len(plan))
	for _, e := range plan {
		entries[e.Name] = e
	}
	d := &skillDriver{app: a, git: g, repo: repo, commit: commit, installDir: installDir, remoteMode: remoteMode, newTemp: newTemp, entries: entries}
	registerDriver("skill", "skill", d)
	return d
}

// skillUnit 把 lock 条目映射成 Unit；版本用树哈希，与"内容是版本"的语义一致。
func skillUnit(e Entry, installDir string) Unit {
	return Unit{
		Kind:    "skill",
		ID:      e.Name,
		Manager: "skill",
		Version: e.TreeHash,
		Install: InstallSpec{Dir: installDir},
	}
}

func (d *skillDriver) target(id string) string {
	return filepath.Join(d.installDir, id)
}

// Prepare 确保安装根是真实目录；如果是整目录软链，删掉软链再建目录。
func (d *skillDriver) Prepare() (bool, error) {
	return ensureRealInstallDir(d.installDir)
}

func (d *skillDriver) Probe(u Unit) (Probe, error) {
	target := d.target(u.ID)
	return Probe{Installed: isDir(target), Path: target, Manager: "skill", Writable: true}, nil
}

// Resolve：技能没有上游解析步骤，版本由 lock 的树哈希固定。
func (d *skillDriver) Resolve(u Unit, want string) (Unit, error) {
	return u, nil
}

func (d *skillDriver) Plan(u Unit, p Probe) (Plan, error) {
	to := d.target(u.ID)
	pl := Plan{To: u.Version, Reason: "将覆盖 " + to}
	if p.Installed {
		pl.Action = ActionUpgrade
	} else {
		pl.Action = ActionInstall
	}
	return pl, nil
}

// Apply：物化来源，然后整目录原子替换。失败时 replaceDir 内部已回滚。
func (d *skillDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error {
	if opt.DryRun {
		return nil
	}
	e, ok := d.entries[u.ID]
	if !ok {
		return fmt.Errorf("技能 %s 不在本次计划中", u.ID)
	}
	src, err := d.materialize(e)
	if err != nil {
		return err
	}
	return replaceDir(d.target(u.ID), src)
}

// Verify：安装后按 lock 的树哈希复核，防止替换过程把内容弄坏。
func (d *skillDriver) Verify(u Unit) error {
	state, err := hashTree(d.target(u.ID))
	if err != nil {
		return fmt.Errorf("安装后校验失败: %w", err)
	}
	if state.Hash != u.Version {
		return fmt.Errorf("安装后内容与 lock 不一致（lock %s，实际 %s）；先运行 skills update", shortSHA(u.Version), shortSHA(state.Hash))
	}
	return nil
}

// materialize 把条目的来源落到一个目录：registry 走 git archive，builtin 直接校验本地/远端树。
func (d *skillDriver) materialize(e Entry) (string, error) {
	switch {
	case e.remote():
		tmp, err := d.newTemp()
		if err != nil {
			return "", err
		}
		if err := d.git.archive(e.Repo, e.Commit, e.Path, tmp); err != nil {
			return "", err
		}
		if err := verifyTree(tmp, e); err != nil {
			return "", err
		}
		return tmp, nil
	case d.remoteMode:
		tmp, err := d.newTemp()
		if err != nil {
			return "", err
		}
		if err := d.git.archive(d.repo, d.commit, e.Path, tmp); err != nil {
			return "", err
		}
		if e.builtin() {
			if err := verifyTree(tmp, e); err != nil {
				return "", err
			}
		}
		return tmp, nil
	default:
		src := d.app.dest(e.Name)
		if !isDir(src) {
			return "", fmt.Errorf("源目录不存在: %s（先运行 skills update 修复 builtin，或检查 vendor 目录）", src)
		}
		if e.builtin() {
			if err := verifyTree(src, e); err != nil {
				return "", fmt.Errorf("%v（先运行 skills update）", err)
			}
		}
		return src, nil
	}
}

// ensureRealInstallDir 确保安装根是真实目录；如果是软链，删掉软链再建目录。
func ensureRealInstallDir(dir string) (bool, error) {
	fi, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return false, os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(dir); err != nil {
			return false, err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
		return true, nil
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("%s 已存在且不是目录", dir)
	}
	return false, nil
}

// verifyTree 校验目录内容与 lock 记录的树哈希一致。
func verifyTree(dir string, e Entry) error {
	state, err := hashTree(dir)
	if err != nil {
		return fmt.Errorf("计算目录哈希失败: %w", err)
	}
	if state.Hash != e.TreeHash {
		return fmt.Errorf("内容与 lock 不一致（lock %s，实际 %s）；先运行 skills update", shortSHA(e.TreeHash), shortSHA(state.Hash))
	}
	return nil
}
