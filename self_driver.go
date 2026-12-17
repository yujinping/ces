package main

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// selfDriver：工具自带官方自更新命令（如 `uv self update`），版本从 GitHub latest tag 取。
// 核心只负责 Probe/Plan 与调用官方命令，不碰安装目录。
type selfDriver struct {
	gh *releaseDriver // 复用 release 的 GitHub API 访问
}

func (d *selfDriver) Probe(u Unit) (Probe, error) {
	p := Probe{Manager: "self"}
	path, err := exec.LookPath(u.Install.Cmd)
	if err != nil {
		return p, nil
	}
	real := path
	if r, rerr := filepath.EvalSymlinks(path); rerr == nil {
		real = r
	}
	p.Installed = true
	p.Path = real
	p.Manager = "self"
	p.Writable = writableDir(filepath.Dir(real))
	p.Version = probeVersion(real)
	return p, nil
}

// Resolve：指定版本直接用；否则读 source.repo 的最新 release tag。
func (d *selfDriver) Resolve(u Unit, want string) (Unit, error) {
	if want != "" && want != "latest" {
		u.Version = want
		return u, nil
	}
	if u.Source.Repo == "" {
		return u, fmt.Errorf("%s: self 需要 source.repo 才能查最新版本", u.ID)
	}
	if d.gh == nil {
		return u, fmt.Errorf("%s: 没有配置 GitHub API", u.ID)
	}
	// 优先用 releases/latest 的跳转取 tag，不花 GitHub API 配额；跳转失败再退到 API。
	version := ""
	tag, terr := d.gh.latestReleaseTag(u.Source.Repo)
	if terr == nil {
		version = strings.TrimPrefix(strings.TrimSpace(tag), "v")
	} else if rel, err := d.gh.fetchRelease(u.Source.Repo, ""); err == nil {
		version = strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	} else {
		return u, err
	}
	if version == "" {
		return u, fmt.Errorf("%s: %s 的 latest release 没有 tag", u.ID, u.Source.Repo)
	}
	u.Version = version
	return u, nil
}

func (d *selfDriver) Plan(u Unit, p Probe) (Plan, error) {
	pl := Plan{From: p.Version, To: u.Version}
	switch {
	case !p.Installed:
		pl.Action = ActionInstall
		pl.Reason = "未安装"
	case p.Version != "" && p.Version == u.Version:
		pl.Action = ActionSkip
		pl.Reason = "已是目标版本"
	case p.Version == "":
		pl.Action = ActionUpgrade
		pl.Reason = "读不到当前版本，交给自更新命令"
	case compareVersion(p.Version, u.Version) < 0:
		pl.Action = ActionUpgrade
		pl.Reason = "升级"
	default:
		pl.Action = ActionDowngrade
		pl.Reason = "降级（取决于工具是否支持）"
	}
	if p.Installed && !p.Writable {
		pl.Action = ActionBlocked
		pl.Reason = fmt.Sprintf("安装位置不可写：%s（不自动 sudo）", filepath.Dir(p.Path))
	}
	return pl, nil
}

// Apply：调工具自己的官方更新命令（shell 执行，支持带参数的命令串）。
func (d *selfDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error {
	if opt.DryRun {
		return nil
	}
	if strings.TrimSpace(u.SelfUpdateCmd) == "" {
		return fmt.Errorf("%s: self_update_cmd 为空", u.ID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// 支持 $VERSION/$OS/$ARCH/$TRIPLE 模板，使锁能精确指定更新到的版本。
	line := expandTemplate(u.SelfUpdateCmd, templateVars(u.Version, currentPlatform()))
	cmd := exec.CommandContext(ctx, "sh", "-c", line)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: 自更新命令失败 %v: %s", u.ID, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (d *selfDriver) Verify(u Unit) error {
	p, err := d.Probe(u)
	if err != nil {
		return err
	}
	if !p.Installed {
		return fmt.Errorf("%s: 自更新后找不到命令 %s", u.ID, u.Install.Cmd)
	}
	if u.Version != "" && p.Version != "" && p.Version != u.Version {
		return fmt.Errorf("%s: 期望 %s，实际 %s", u.ID, u.Version, p.Version)
	}
	return nil
}
