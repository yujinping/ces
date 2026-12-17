package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writeRepositoryUserConfig(t *testing.T, repo, ref, binDir, apiURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	body := fmt.Sprintf(`[repository]
repo = %s
ref = %s

[workspace]
root = %s

[tools]
dir = %s
github_api = %s
mirror = %s
`, strconv.Quote(repo), strconv.Quote(ref), strconv.Quote(filepath.Join(t.TempDir(), "stale-workspace")), strconv.Quote(binDir), strconv.Quote(apiURL), strconv.Quote(apiURL))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func releaseSet(versions ...string) map[string]map[string][]byte {
	plat := currentPlatform()
	out := map[string]map[string][]byte{}
	for _, version := range versions {
		bin := fakeBinary(version)
		name := "demo-" + version + "-" + plat + ".bin"
		out["v"+version] = map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	}
	return out
}

func TestToolUpgradeUsesConfiguredRepositoryWithoutRoot(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	fg := newFakeGitHub(t, releaseSet("1.0.0", "2.0.0"))
	origin, seed := makeCollectionOrigin(t)
	binDir := t.TempDir()
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binDir, fg.srv.URL)

	if code := cmdToolUpgrade([]string{"--config", cfgPath, "--version", "2.0.0"}); code != 0 {
		t.Fatalf("upgrade 退出码 %d", code)
	}
	got := mustGit(t, origin, "show", "main:"+toolLockRelPath("demo"))
	u, err := parseUnit([]byte(got), "remote lock")
	if err != nil || u.Version != "2.0.0" {
		t.Fatalf("远端锁未升级: version=%q err=%v", u.Version, err)
	}
	body, err := os.ReadFile(filepath.Join(binDir, "demo"))
	if err != nil || !strings.Contains(string(body), "2.0.0") {
		t.Fatalf("本机未升级: err=%v body=%q", err, body)
	}
	seedBody, _ := os.ReadFile(filepath.Join(seed, toolLockRelPath("demo")))
	if !strings.Contains(string(seedBody), `"version": "1.0.0"`) {
		t.Fatalf("发布不应改写用户的 seed workspace: %s", seedBody)
	}
}

func TestToolUpgradeRejectsRootOnlyMode(t *testing.T) {
	if code := cmdToolUpgrade([]string{"--root", t.TempDir()}); code != 2 {
		t.Fatalf("工具发布命令不应接受 --root，实际退出码 %d", code)
	}
}

func TestToolSyncPublishesDurablePendingBeforeConverging(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	stateDir := t.TempDir()
	t.Setenv("CES_STATE", stateDir)
	fg := newFakeGitHub(t, releaseSet("1.0.0", "2.0.0"))
	origin, _ := makeCollectionOrigin(t)
	binDir := t.TempDir()
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binDir, fg.srv.URL)
	hook := filepath.Join(origin, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolUpgrade([]string{"--config", cfgPath, "--version", "2.0.0"}); code == 0 {
		t.Fatal("push 被拒绝时 upgrade 应返回非零")
	}
	gotRemote := mustGit(t, origin, "show", "main:"+toolLockRelPath("demo"))
	if !strings.Contains(gotRemote, `"version": "1.0.0"`) {
		t.Fatalf("失败的 push 不应改变远端锁: %s", gotRemote)
	}
	store, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	records, err := store.List()
	if err != nil || len(records) != 1 || records[0].Unit.Version != "2.0.0" {
		t.Fatalf("待发布记录不完整: %+v %v", records, err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if code := cmdToolSync([]string{"--config", cfgPath}); code != 0 {
		t.Fatalf("恢复 push 后 sync 退出码 %d", code)
	}
	gotRemote = mustGit(t, origin, "show", "main:"+toolLockRelPath("demo"))
	if !strings.Contains(gotRemote, `"version": "2.0.0"`) {
		t.Fatalf("sync 应先发布 pending: %s", gotRemote)
	}
	records, _ = store.List()
	if len(records) != 0 {
		t.Fatalf("发布成功后 pending 应清空: %+v", records)
	}
}
