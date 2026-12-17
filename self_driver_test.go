package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSelfDriverProbeResolveApplyVerify(t *testing.T) {
	// 假的 uv：版本存在文件里，`uv self update` 把它改成 0.6.0
	state := filepath.Join(t.TempDir(), "uv-version")
	if err := os.WriteFile(state, []byte("0.5.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := `
case "$1" in
  --version) echo "uv $(cat "$UV_STATE")" ;;
  self)
    echo "$@" >> "$UV_LOG"
    echo "0.6.0" > "$UV_STATE"
    ;;
esac
`
	t.Setenv("UV_STATE", state)
	logPath := filepath.Join(t.TempDir(), "uv.log")
	t.Setenv("UV_LOG", logPath)
	writeFakeScript(t, "uv", body)

	fg := newFakeGitHub(t, map[string]map[string][]byte{"v0.6.0": {}})
	cfg := testConfig(fg.srv.URL, "")
	drv := &selfDriver{gh: newReleaseDriver(cfg)}

	u := Unit{
		Kind:          "tool",
		ID:            "uv",
		Manager:       "self",
		Source:        Source{Repo: "astral-sh/uv"},
		SelfUpdateCmd: "uv self update",
		Version:       "0.5.0",
		Install:       InstallSpec{Cmd: "uv"},
	}

	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !p.Installed || p.Version != "0.5.0" || p.Manager != "self" {
		t.Fatalf("Probe 不对: %+v", p)
	}

	resolved, err := drv.Resolve(u, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Version != "0.6.0" {
		t.Fatalf("Resolve 应取 latest tag 0.6.0，实际 %q", resolved.Version)
	}

	pl, err := drv.Plan(resolved, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionUpgrade {
		t.Fatalf("应 upgrade，实际 %q", pl.Action)
	}
	if err := drv.Apply(resolved, pl, ApplyOpts{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "self update") {
		t.Fatalf("应执行官方自更新命令，日志: %q", logged)
	}
	if err := drv.Verify(resolved); err != nil {
		t.Fatalf("Apply 后 Verify 应通过: %v", err)
	}
}

func TestSelfApplyExpandsVersionTemplate(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "upd.log")
	t.Setenv("FAKEUPD_LOG", logPath)
	writeFakeScript(t, "fakeupd", `
case "$1" in
  --version) echo "fakeupd 0.5.0" ;;
  update) echo "$@" >> "$FAKEUPD_LOG" ;;
esac
`)
	drv := &selfDriver{}
	u := Unit{
		Kind:          "tool",
		ID:            "fakeupd",
		Manager:       "self",
		Source:        Source{Repo: "o/r"},
		Version:       "0.6.2",
		Install:       InstallSpec{Cmd: "fakeupd"},
		SelfUpdateCmd: "fakeupd update --version $VERSION",
	}
	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	pl, err := drv.Plan(u, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := drv.Apply(u, pl, ApplyOpts{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "update --version 0.6.2") {
		t.Fatalf("$VERSION 应展开为目标版本，日志: %q", logged)
	}
}

func TestSelfResolveUsesReleaseRedirectWithoutAPI(t *testing.T) {
	var apiHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			apiHits.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/o/r/releases/latest":
			w.Header().Set("Location", "/o/r/releases/tag/v1.2.3")
			w.WriteHeader(http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("CES_GH_WEB", srv.URL)
	drv := &selfDriver{gh: newReleaseDriver(testConfig(srv.URL, ""))}
	u := Unit{Kind: "tool", ID: "dws", Manager: "self", Source: Source{Repo: "o/r"}}
	resolved, err := drv.Resolve(u, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Version != "1.2.3" {
		t.Fatalf("应解析出 1.2.3: %q", resolved.Version)
	}
	if apiHits.Load() != 0 {
		t.Fatalf("走跳转就不该碰 api.github.com，实际调用 %d 次", apiHits.Load())
	}
}

func TestSelfResolveFallsBackToAPIWhenRedirectFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/r/releases/latest":
			http.NotFound(w, r)
		case "/repos/o/r/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","assets":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("CES_GH_WEB", srv.URL)
	drv := &selfDriver{gh: newReleaseDriver(testConfig(srv.URL, ""))}
	u := Unit{Kind: "tool", ID: "dws", Manager: "self", Source: Source{Repo: "o/r"}}
	resolved, err := drv.Resolve(u, "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Version != "1.2.3" {
		t.Fatalf("应回退到 API 解析出 1.2.3: %q", resolved.Version)
	}
}
