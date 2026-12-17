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
	origin, a, b := setupTwoClones(t, fg.srv.URL)
	binA, binB := t.TempDir(), t.TempDir()

	// A：upgrade 到指定版本 3.0.0 → 写锁 → commit → push
	if code := cmdToolUpgrade([]string{"--root", a, "--dir", binA, "--version", "3.0.0"}); code != 0 {
		t.Fatalf("A upgrade 退出码 %d", code)
	}
	units, err := loadToolsDir(a)
	if err != nil || len(units) != 1 || units[0].Version != "3.0.0" {
		t.Fatalf("A 的锁应升到 3.0.0: %+v %v", units, err)
	}
	if !strings.Contains(mustGit(t, origin, "log", "--oneline", "-1"), "bump demo") {
		t.Fatalf("origin 应收到 bump 提交: %s", mustGit(t, origin, "log", "--oneline", "-3"))
	}
	if units[0].UpdatedBy == "" || units[0].UpdatedAt == "" {
		t.Fatalf("应写 updated_by/updated_at: %+v", units[0])
	}

	// B：git pull 后 sync，版本与 A 一致
	mustGit(t, b, "pull", "-q", "--rebase")
	if code := cmdToolSync([]string{"--root", b, "--dir", binB}); code != 0 {
		t.Fatalf("B sync 退出码 %d", code)
	}
	gotB, _ := os.ReadFile(filepath.Join(binB, "demo"))
	if !strings.Contains(string(gotB), "3.0.0") {
		t.Fatalf("B 应装到 3.0.0: %q", gotB)
	}

	// 只升不降：指定更低版本 → skip（退出码 0，版本不动）
	if code := cmdToolUpgrade([]string{"--root", a, "--dir", binA, "--version", "2.0.0"}); code != 0 {
		t.Fatalf("指定低版本应 skip 而不是报错，退出码 %d", code)
	}
	gotA, _ := os.ReadFile(filepath.Join(binA, "demo"))
	if !strings.Contains(string(gotA), "3.0.0") {
		t.Fatalf("upgrade 不应降级: %q", gotA)
	}

	// push 失败：给 origin 装一个拒绝 push 的 hook → 本地提交保留 + pending 生成
	hook := filepath.Join(origin, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolUpgrade([]string{"--root", a, "--dir", binA}); code == 0 {
		t.Fatal("push 失败时 upgrade 应返回非 0")
	}
	if _, statErr := os.Stat(filepath.Join(a, ".git", "ces-pending", "demo.json")); statErr != nil {
		t.Fatalf("push 失败后应写 pending: %v", statErr)
	}
	units, _ = loadToolsDir(a)
	if units[0].Version != "5.0.0" {
		t.Fatalf("锁应已本地升到 5.0.0: %+v", units)
	}
	// 去掉 hook 恢复远端后，sync 开头会 flush pending 把提交推上去
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolSync([]string{"--root", a, "--dir", binA}); code != 0 {
		t.Fatalf("恢复远端后 sync 退出码 %d", code)
	}
	if _, statErr := os.Stat(filepath.Join(a, ".git", "ces-pending", "demo.json")); !os.IsNotExist(statErr) {
		t.Fatalf("flush 成功后 pending 应被删除: %v", statErr)
	}
	if !strings.Contains(mustGit(t, origin, "log", "--oneline", "-1"), "5.0.0") {
		t.Fatalf("origin 应收到 5.0.0 的提交: %s", mustGit(t, origin, "log", "--oneline", "-2"))
	}
}

func TestMergeUnitsSemantically(t *testing.T) {
	sha := strings.Repeat("b", 64)
	a := demoUnit("3.0.0")
	a.Artifacts = map[string]Artifact{
		"linux-amd64":  {Name: "demo-3.0.0-linux-amd64", SHA256: sha},
		"darwin-amd64": {Name: "demo-3.0.0-darwin-amd64", SHA256: sha},
	}
	b := demoUnit("4.0.0")
	b.Artifacts = map[string]Artifact{
		"darwin-amd64": {Name: "demo-4.0.0-darwin-amd64", SHA256: sha},
		"linux-arm64":  {Name: "demo-4.0.0-linux-arm64", SHA256: sha},
	}
	m := mergeUnitsSemantically(a, b)
	if m.Version != "4.0.0" {
		t.Fatalf("版本高者胜，实际 %q", m.Version)
	}
	if len(m.Artifacts) != 3 {
		t.Fatalf("artifacts 应取并集（3 个），实际 %+v", m.Artifacts)
	}
	if m.Artifacts["darwin-amd64"].Name != "demo-4.0.0-darwin-amd64" {
		t.Fatalf("同平台应以版本高者为准: %+v", m.Artifacts["darwin-amd64"])
	}
	if m.Artifacts["linux-amd64"].Name != "demo-3.0.0-linux-amd64" {
		t.Fatalf("并集应保留低版本独有平台: %+v", m.Artifacts)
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

	errOut := captureStderr(t, func() {
		if code := cmdToolUpgrade([]string{"--root", root, "--dir", binDir, "--no-push", "--jobs", "2"}); code != 0 {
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
	units, err := loadToolsDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range units {
		if u.Version != "2.0.0" {
			t.Fatalf("%s 应升到 2.0.0: %+v", u.ID, u)
		}
	}
	if got := mustGit(t, root, "log", "--oneline"); strings.Count(got, "bump demo") != 2 {
		t.Fatalf("每个工具应各有一个 bump 提交: %s", got)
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
	item, err := upgradeOne(t.TempDir(), defaultConfig(), "", u, "", false, false)
	if err != nil {
		t.Fatalf("upgradeOne: %v", err)
	}
	if item.Action != ActionSkip {
		t.Fatalf("应 skip: %+v", item)
	}
}
