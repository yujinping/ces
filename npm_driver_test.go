package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFakeScript 在临时目录放一个假的可执行脚本，并把该目录放到 PATH 最前面。
func writeFakeScript(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

const fakeNpmBody = `
case "$1" in
  ls)
    echo '{"name":"lib","dependencies":{"@scope/lint":{"version":"1.2.3","path":"/fake/lib/node_modules/@scope/lint"}}}'
    ;;
  view)
    case "$2" in
      *@2.0.0) echo "2.0.0" ;;
      *) echo "2.0.0" ;;
    esac
    ;;
  i)
    echo "$@" >> "$NPM_LOG"
    ;;
esac
`

func TestNpmProbeResolvePlanApplyVerify(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "npm.log")
	t.Setenv("NPM_LOG", logPath)
	writeFakeScript(t, "npm", fakeNpmBody)
	drv := &npmDriver{}

	u := Unit{
		Kind:    "tool",
		ID:      "lint",
		Manager: "npm",
		Source:  Source{Package: "@scope/lint"},
		Version: "1.2.3",
		Install: InstallSpec{Cmd: "lint"},
	}

	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !p.Installed || p.Version != "1.2.3" || p.Manager != "npm" {
		t.Fatalf("Probe 不对: %+v", p)
	}
	pl, err := drv.Plan(u, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionSkip {
		t.Fatalf("同版本应 skip，实际 %q", pl.Action)
	}

	// Resolve 指定版本 → 走 npm view pkg@ver
	resolved, err := drv.Resolve(u, "2.0.0")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Version != "2.0.0" {
		t.Fatalf("Resolve 版本不对: %q", resolved.Version)
	}
	pl2, _ := drv.Plan(resolved, p)
	if pl2.Action != ActionUpgrade {
		t.Fatalf("应 upgrade，实际 %q", pl2.Action)
	}
	if err := drv.Apply(resolved, pl2, ApplyOpts{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "i -g @scope/lint@2.0.0") {
		t.Fatalf("Apply 应执行 npm i -g @scope/lint@2.0.0，实际日志: %q", logged)
	}
	// Verify：npm ls 还是 1.2.3 → 不通过
	if err := drv.Verify(resolved); err == nil {
		t.Fatal("版本不一致时 Verify 应失败")
	}
}

func TestNpmPlanDowngrade(t *testing.T) {
	writeFakeScript(t, "npm", fakeNpmBody)
	drv := &npmDriver{}
	u := Unit{Kind: "tool", ID: "lint", Manager: "npm", Source: Source{Package: "@scope/lint"}, Version: "1.0.0", Install: InstallSpec{Cmd: "lint"}}
	p, _ := drv.Probe(u)
	pl, err := drv.Plan(u, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionDowngrade {
		t.Fatalf("sync 允许降级，应 downgrade，实际 %q", pl.Action)
	}
}
