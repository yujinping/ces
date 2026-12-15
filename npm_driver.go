package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// npmDriver：npm 全局包，精确版本（npm i -g <pkg>@<version>）。
// 用 `npm ls -g --json` 做 Probe/Verify，`npm view` 做 Resolve。
type npmDriver struct{}

type npmDep struct {
	Version string `json:"version"`
	Path    string `json:"path"`
}

func (d *npmDriver) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "npm", args...)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		return text, fmt.Errorf("npm %s 失败: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(text))
	}
	return text, nil
}

func (d *npmDriver) listGlobal() (map[string]npmDep, error) {
	out, err := d.run("ls", "-g", "--json", "--depth=0")
	// npm ls 在有 extraneous/peer 问题时退出码非 0，但 JSON 仍可用
	var parsed struct {
		Dependencies map[string]npmDep `json:"dependencies"`
	}
	if jerr := json.Unmarshal([]byte(out), &parsed); jerr != nil {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("解析 npm ls 输出失败: %w", jerr)
	}
	if parsed.Dependencies == nil {
		parsed.Dependencies = map[string]npmDep{}
	}
	return parsed.Dependencies, nil
}

func (d *npmDriver) Probe(u Unit) (Probe, error) {
	deps, err := d.listGlobal()
	if err != nil {
		return Probe{}, err
	}
	p := Probe{Manager: "npm", Writable: true}
	dep, ok := deps[u.Source.Package]
	if !ok {
		return p, nil
	}
	p.Installed = true
	p.Version = dep.Version
	p.Path = dep.Path
	return p, nil
}

// Resolve：want 为空/"latest" → `npm view <pkg> version`；否则 `npm view <pkg>@<want> version`。
func (d *npmDriver) Resolve(u Unit, want string) (Unit, error) {
	spec := u.Source.Package
	if want != "" && want != "latest" {
		spec = u.Source.Package + "@" + want
	}
	out, err := d.run("view", spec, "version")
	if err != nil {
		return u, err
	}
	// npm view 可能输出多行（多版本匹配），取最后一个 semver
	version := ""
	for _, line := range strings.Split(out, "\n") {
		if v := parseVersionOutput(line); v != "" {
			version = v
		}
	}
	if version == "" {
		return u, fmt.Errorf("npm view %s 没有返回版本: %q", spec, strings.TrimSpace(out))
	}
	u.Version = version
	return u, nil
}

func (d *npmDriver) Plan(u Unit, p Probe) (Plan, error) {
	pl := Plan{From: p.Version, To: u.Version}
	switch {
	case !p.Installed:
		pl.Action = ActionInstall
		pl.Reason = "未安装"
	case p.Version != "" && p.Version == u.Version:
		pl.Action = ActionSkip
		pl.Reason = "已是目标版本"
	case p.Version == "":
		pl.Action = ActionInstall
		pl.Reason = "读不到当前版本，按重装处理"
	case compareVersion(p.Version, u.Version) < 0:
		pl.Action = ActionUpgrade
		pl.Reason = "升级"
	default:
		pl.Action = ActionDowngrade
		pl.Reason = "降级"
	}
	if p.Installed && !p.Writable {
		pl.Action = ActionBlocked
		pl.Reason = "npm 全局目录不可写（不自动 sudo）；请检查 npm prefix 权限"
	}
	return pl, nil
}

func (d *npmDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error {
	if opt.DryRun {
		return nil
	}
	spec := u.Source.Package + "@" + u.Version
	if _, err := d.run("i", "-g", spec); err != nil {
		return err
	}
	return nil
}

func (d *npmDriver) Verify(u Unit) error {
	p, err := d.Probe(u)
	if err != nil {
		return err
	}
	if !p.Installed {
		return fmt.Errorf("%s: 安装后 npm 里找不到 %s", u.ID, u.Source.Package)
	}
	if u.Version != "" && p.Version != u.Version {
		return fmt.Errorf("%s: 期望 %s，npm 里是 %s", u.ID, u.Version, p.Version)
	}
	return nil
}
