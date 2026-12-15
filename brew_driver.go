package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// brewDriver：只报告托管现状，绝不手改 Homebrew 安装目录。
// Probe/Resolve 调 `brew info --json=v2`；需要变更时 Plan 返回 blocked + 建议命令。
type brewDriver struct{}

type brewInfo struct {
	Formulae []struct {
		Name     string `json:"name"`
		Versions struct {
			Stable string `json:"stable"`
		} `json:"versions"`
		Installed []struct {
			Version string `json:"version"`
		} `json:"installed"`
	} `json:"formulae"`
}

func (d *brewDriver) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "brew", args...)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		return text, fmt.Errorf("brew %s 失败: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(text))
	}
	return text, nil
}

func (d *brewDriver) info(formula string) (brewInfo, error) {
	out, err := d.run("info", "--json=v2", formula)
	if err != nil {
		return brewInfo{}, err
	}
	var info brewInfo
	if jerr := json.Unmarshal([]byte(out), &info); jerr != nil {
		return brewInfo{}, fmt.Errorf("解析 brew info 输出失败: %w", jerr)
	}
	if len(info.Formulae) == 0 {
		return brewInfo{}, fmt.Errorf("brew info %s 没有 formula", formula)
	}
	return info, nil
}

func (d *brewDriver) Probe(u Unit) (Probe, error) {
	info, err := d.info(u.Source.Formula)
	if err != nil {
		return Probe{}, err
	}
	p := Probe{Manager: "brew", Writable: false} // brew 的东西不由我们写
	installed := info.Formulae[0].Installed
	if len(installed) == 0 {
		return p, nil
	}
	p.Installed = true
	p.Version = installed[len(installed)-1].Version
	return p, nil
}

func (d *brewDriver) Resolve(u Unit, want string) (Unit, error) {
	info, err := d.info(u.Source.Formula)
	if err != nil {
		return u, err
	}
	if want != "" && want != "latest" {
		u.Version = want
		return u, nil
	}
	stable := info.Formulae[0].Versions.Stable
	if stable == "" {
		return u, fmt.Errorf("brew info %s 没有 stable 版本", u.Source.Formula)
	}
	u.Version = stable
	return u, nil
}

func (d *brewDriver) Plan(u Unit, p Probe) (Plan, error) {
	pl := Plan{From: p.Version, To: u.Version}
	switch {
	case p.Installed && p.Version == u.Version:
		pl.Action = ActionSkip
		pl.Reason = "已是目标版本（brew 托管）"
	case !p.Installed:
		pl.Action = ActionBlocked
		pl.Reason = fmt.Sprintf("由 brew 托管：brew install %s", u.Source.Formula)
	default:
		pl.Action = ActionBlocked
		pl.Reason = fmt.Sprintf("由 brew 托管：brew upgrade %s（当前 %s，期望 %s）", u.Source.Formula, p.Version, u.Version)
	}
	return pl, nil
}

// Apply：brew 托管的工具不手改安装目录。
func (d *brewDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error {
	return fmt.Errorf("%s 由 brew 托管，不替换文件；请运行 brew upgrade %s", u.ID, u.Source.Formula)
}

func (d *brewDriver) Verify(u Unit) error {
	p, err := d.Probe(u)
	if err != nil {
		return err
	}
	if !p.Installed {
		return fmt.Errorf("%s: brew 里没有 %s", u.ID, u.Source.Formula)
	}
	if u.Version != "" && p.Version != u.Version {
		return fmt.Errorf("%s: 期望 %s，brew 里是 %s", u.ID, u.Version, p.Version)
	}
	return nil
}
