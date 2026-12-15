package main

import (
	"strings"
	"testing"
)

const fakeBrewBody = `
case "$1" in
  info)
    echo '{"formulae":[{"name":"jq","versions":{"stable":"1.7.1"},"installed":[{"version":"1.7.0"}]}]}'
    ;;
  --prefix)
    echo "/fake/opt/homebrew/opt/jq"
    ;;
esac
`

func TestBrewProbeResolvePlan(t *testing.T) {
	writeFakeScript(t, "brew", fakeBrewBody)
	drv := &brewDriver{}

	u := Unit{Kind: "tool", ID: "jq", Manager: "brew", Source: Source{Formula: "jq"}, Version: "1.7.1", Install: InstallSpec{Cmd: "jq"}}

	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !p.Installed || p.Version != "1.7.0" || p.Manager != "brew" {
		t.Fatalf("Probe 不对: %+v", p)
	}

	resolved, err := drv.Resolve(u, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Version != "1.7.1" {
		t.Fatalf("Resolve 应取 versions.stable，实际 %q", resolved.Version)
	}

	pl, err := drv.Plan(resolved, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionBlocked {
		t.Fatalf("brew 托管应 blocked，实际 %q", pl.Action)
	}
	if !strings.Contains(pl.Reason, "brew upgrade jq") {
		t.Fatalf("blocked 原因应给出 brew upgrade jq: %q", pl.Reason)
	}

	// 版本一致 → skip（不打扰）
	p.Version = "1.7.1"
	pl2, _ := drv.Plan(resolved, p)
	if pl2.Action != ActionSkip {
		t.Fatalf("版本一致应 skip，实际 %q", pl2.Action)
	}

	if err := drv.Apply(resolved, pl, ApplyOpts{}); err == nil {
		t.Fatal("brew driver 不应自己替换文件，Apply 应返回错误")
	}
}
