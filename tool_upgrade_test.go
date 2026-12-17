package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func setupTwoClones(t *testing.T, apiURL string) (origin, a, b string) {
	t.Helper()
	base := t.TempDir()
	origin = filepath.Join(base, "origin.git")
	mustGit(t, base, "init", "--bare", "-b", "main", origin)

	a = filepath.Join(base, "A")
	mustGit(t, base, "init", "-b", "main", a)
	cfgDir := filepath.Join(a, "config", "skills")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgText := fmt.Sprintf("[tools]\ngithub_api = %q\nmirror = %q\n", apiURL, apiURL)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveUnit(a, demoUnit("1.0.0")); err != nil {
		t.Fatal(err)
	}
	mustGit(t, a, "add", "-A")
	mustGit(t, a, "commit", "-q", "-m", "init")
	mustGit(t, a, "remote", "add", "origin", origin)
	mustGit(t, a, "push", "-q", "-u", "origin", "main")

	b = filepath.Join(base, "B")
	mustGit(t, base, "clone", "-q", origin, b)
	return origin, a, b
}

func TestToolUpgradePushAndPending(t *testing.T) {
	plat := currentPlatform()
	mk := func(version string) map[string][]byte {
		bin := fakeBinary(version)
		name := "demo-" + version + "-" + plat + ".bin"
		return map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	}
	fg := newFakeGitHub(t, map[string]map[string][]byte{
		"v1.0.0": mk("1.0.0"), "v2.0.0": mk("2.0.0"), "v3.0.0": mk("3.0.0"), "v4.0.0": mk("4.0.0"), "v5.0.0": mk("5.0.0"),
	})
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin, seed, _ := setupTwoClones(t, fg.srv.URL)
	binA, binB := t.TempDir(), t.TempDir()
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binA, fg.srv.URL)

	if code := cmdToolUpgrade([]string{"--config", cfgPath, "--dir", binA, "--version", "3.0.0"}); code != 0 {
		t.Fatalf("upgrade 退出码 %d", code)
	}
	u := remoteToolUnit(t, origin, "demo")
	if u.Version != "3.0.0" || u.UpdatedBy == "" || u.UpdatedAt == "" {
		t.Fatalf("远端锁未升级或缺少更新信息: %+v", u)
	}
	if !strings.Contains(mustGit(t, origin, "log", "--oneline", "-1"), "bump demo") {
		t.Fatalf("origin 应收到 bump 提交: %s", mustGit(t, origin, "log", "--oneline", "-3"))
	}
	seedUnits, _ := loadToolsDir(seed)
	if len(seedUnits) != 1 || seedUnits[0].Version != "1.0.0" {
		t.Fatalf("发布不应改写本地 seed workspace: %+v", seedUnits)
	}

	if code := cmdToolSync([]string{"--config", cfgPath, "--dir", binB}); code != 0 {
		t.Fatalf("另一台机器 sync 退出码 %d", code)
	}
	gotB, _ := os.ReadFile(filepath.Join(binB, "demo"))
	if !strings.Contains(string(gotB), "3.0.0") {
		t.Fatalf("另一台机器应装到 3.0.0: %q", gotB)
	}

	if code := cmdToolUpgrade([]string{"--config", cfgPath, "--dir", binA, "--version", "2.0.0"}); code != 0 {
		t.Fatalf("指定低版本应 skip 而不是报错，退出码 %d", code)
	}
	gotA, _ := os.ReadFile(filepath.Join(binA, "demo"))
	if !strings.Contains(string(gotA), "3.0.0") {
		t.Fatalf("upgrade 不应降级: %q", gotA)
	}

	hook := filepath.Join(origin, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolUpgrade([]string{"--config", cfgPath, "--dir", binA}); code == 0 {
		t.Fatal("push 失败时 upgrade 应返回非 0")
	}
	if u := remoteToolUnit(t, origin, "demo"); u.Version != "3.0.0" {
		t.Fatalf("失败 push 不应改远端锁: %+v", u)
	}
	gotA, _ = os.ReadFile(filepath.Join(binA, "demo"))
	if !strings.Contains(string(gotA), "5.0.0") {
		t.Fatalf("push 失败时本机版本应保持 5.0.0: %q", gotA)
	}
	store, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.List()
	if err != nil || len(records) != 1 || records[0].Unit.Version != "5.0.0" || records[0].Stage != pendingInstalled {
		t.Fatalf("push 失败应留下可重试记录: %+v %v", records, err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolSync([]string{"--config", cfgPath, "--dir", binA}); code != 0 {
		t.Fatalf("恢复远端后 sync 退出码 %d", code)
	}
	if u := remoteToolUnit(t, origin, "demo"); u.Version != "5.0.0" {
		t.Fatalf("sync 应发布待恢复版本: %+v", u)
	}
	records, _ = store.List()
	if len(records) != 0 {
		t.Fatalf("发布成功后 pending 应被删除: %+v", records)
	}
}

// 两个工具同时 upgrade：进度提示先打出来，且确实并发在查最新版本。
func TestToolUpgradeConcurrentAndPrompt(t *testing.T) {
	plat := currentPlatform()
	mk := func(version string) map[string][]byte {
		bin := fakeBinary(version)
		name := "demo-" + version + "-" + plat + ".bin"
		return map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	}
	fg := newFakeGitHub(t, map[string]map[string][]byte{
		"v1.0.0": mk("1.0.0"),
		"v2.0.0": mk("2.0.0"),
	})
	// 代理一层 github.com 网页（releases/latest 跳转），记录同时在途的请求数：
	// 两个工具并行查版本时会 >= 2。
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var inFlight, maxInFlight atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		for {
			m := maxInFlight.Load()
			if n <= m || maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
		inFlight.Add(-1)
		resp, err := noFollow.Get(fg.srv.URL + r.URL.Path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer api.Close()
	t.Setenv("CES_GH_WEB", api.URL)

	root, binDir := t.TempDir(), t.TempDir()
	cfgDir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgText := fmt.Sprintf("[tools]\ngithub_api = %q\nmirror = %q\n", api.URL, fg.srv.URL)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"demo1", "demo2"} {
		u := demoUnit("1.0.0")
		u.ID, u.Install.Cmd = id, id
		if err := saveUnit(root, u); err != nil {
			t.Fatal(err)
		}
	}
	mustGit(t, root, "init", "-b", "main")
	mustGit(t, root, "add", "-A")
	mustGit(t, root, "commit", "-q", "-m", "init")
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryOnlyConfig(t, origin, "main", filepath.Join(t.TempDir(), "stale"), binDir)

	errOut := captureStderr(t, func() {
		if code := cmdToolUpgrade([]string{"--config", cfgPath, "--dir", binDir, "--no-push", "--jobs", "2"}); code != 0 {
			t.Errorf("upgrade 退出码 %d", code)
		}
	})
	for _, want := range []string{"[1/2] demo1（release）", "[2/2] demo2（release）"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr 应先打进度提示 %q: %q", want, errOut)
		}
	}
	if got := maxInFlight.Load(); got < 2 {
		t.Fatalf("两个工具应并发查版本，同时在途请求数 = %d", got)
	}
	store, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.List()
	if err != nil || len(records) != 2 {
		t.Fatalf("--no-push 应保存两个待发布记录: %+v %v", records, err)
	}
	for _, rec := range records {
		if rec.Unit.Version != "2.0.0" {
			t.Fatalf("%s 应升到 2.0.0: %+v", rec.ID, rec.Unit)
		}
	}
	for _, id := range []string{"demo1", "demo2"} {
		if u := remoteToolUnit(t, origin, id); u.Version != "1.0.0" {
			t.Fatalf("--no-push 不应发布 %s: %+v", id, u)
		}
	}
}

type barrierDriver struct {
	resolveStarted chan struct{}
	probeStarted   chan struct{}
}

func (d *barrierDriver) Resolve(u Unit, want string) (Unit, error) {
	close(d.resolveStarted)
	select {
	case <-d.probeStarted:
	case <-time.After(3 * time.Second):
		return u, fmt.Errorf("Resolve 没等到并发的 Probe")
	}
	u.Version = "2.0.0"
	return u, nil
}

func (d *barrierDriver) Probe(u Unit) (Probe, error) {
	close(d.probeStarted)
	select {
	case <-d.resolveStarted:
	case <-time.After(3 * time.Second):
		return Probe{}, fmt.Errorf("Probe 没等到并发的 Resolve")
	}
	return Probe{Installed: true, Version: "2.0.0"}, nil
}

func (d *barrierDriver) Plan(u Unit, p Probe) (Plan, error)         { return Plan{Action: ActionSkip}, nil }
func (d *barrierDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error { return nil }
func (d *barrierDriver) Verify(u Unit) error                        { return nil }

// 单个工具内部：Resolve 和 Probe 也要并发（互相等对方的 barrier，串行跑会超时）。
func TestUpgradeOneResolveProbeConcurrent(t *testing.T) {
	const manager = "concurrent-test"
	registerDriver("tool", manager, &barrierDriver{
		resolveStarted: make(chan struct{}),
		probeStarted:   make(chan struct{}),
	})
	defer delete(drivers["tool"], manager)
	u := Unit{Kind: "tool", ID: "x", Manager: manager, Version: "1.0.0", Install: InstallSpec{Cmd: "x"}}
	resolved, probe, err := resolveAndProbeTool(drivers["tool"][manager], u, u, "")
	if err != nil {
		t.Fatalf("resolveAndProbeTool: %v", err)
	}
	if resolved.Version != "2.0.0" || probe.Version != "2.0.0" {
		t.Fatalf("并发结果不对: resolved=%+v probe=%+v", resolved, probe)
	}
}
