package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func demoReleaseFixture(versions ...string) map[string]map[string][]byte {
	plat := currentPlatform()
	out := map[string]map[string][]byte{}
	for _, v := range versions {
		bin := fakeBinary(v)
		name := "demo-" + v + "-" + plat + ".bin"
		out["v"+v] = map[string][]byte{
			name:         bin,
			"SHA256SUMS": sumsFor(map[string][]byte{name: bin}),
		}
	}
	return out
}

func setupRollbackRepo(t *testing.T, apiURL string, versions ...string) string {
	t.Helper()
	root := t.TempDir()
	mustGit(t, root, "init", "-b", "main")
	cfgDir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("[tools]\ngithub_api = %q\nmirror = %q\n", apiURL, apiURL)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		if err := saveUnit(root, demoUnit(v)); err != nil {
			t.Fatal(err)
		}
		mustGit(t, root, "add", "-A")
		mustGit(t, root, "commit", "-q", "-m", "bump demo "+v)
	}
	return root
}

func TestToolRollbackRevertsLockAndSyncs(t *testing.T) {
	fg := newFakeGitHub(t, demoReleaseFixture("1.0.0", "2.0.0"))
	root := setupRollbackRepo(t, fg.srv.URL, "1.0.0", "2.0.0")
	binDir := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binDir, fg.srv.URL)
	var code int
	out := captureStdout(t, func() {
		code = cmdToolRollback([]string{"--config", cfgPath, "--dir", binDir, "demo"})
	})
	if code != 0 {
		t.Fatalf("rollback 退出码 %d", code)
	}
	if !strings.Contains(out, "已回滚 demo: 2.0.0 -> 1.0.0") {
		t.Fatalf("输出缺少回滚提示: %q", out)
	}
	u := remoteToolUnit(t, origin, "demo")
	if u.Version != "1.0.0" {
		t.Fatalf("锁应回到 1.0.0: %+v", u)
	}
	got, err := os.ReadFile(filepath.Join(binDir, "demo"))
	if err != nil {
		t.Fatalf("回滚后应安装 1.0.0: %v", err)
	}
	if !strings.Contains(string(got), "1.0.0") {
		t.Fatalf("安装内容不是 1.0.0: %q", got)
	}
}

func TestToolRollbackToVersion(t *testing.T) {
	fg := newFakeGitHub(t, demoReleaseFixture("1.0.0", "2.0.0", "3.0.0"))
	root := setupRollbackRepo(t, fg.srv.URL, "1.0.0", "2.0.0", "3.0.0")
	binDir := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binDir, fg.srv.URL)
	captureStdout(t, func() {
		if code := cmdToolRollback([]string{"--config", cfgPath, "--dir", binDir, "--to", "1.0.0", "demo"}); code != 0 {
			t.Fatalf("rollback --to 退出码 %d", code)
		}
	})
	u := remoteToolUnit(t, origin, "demo")
	if u.Version != "1.0.0" {
		t.Fatalf("应回到指定版本 1.0.0: %+v", u)
	}
	got, _ := os.ReadFile(filepath.Join(binDir, "demo"))
	if !strings.Contains(string(got), "1.0.0") {
		t.Fatalf("应安装 1.0.0: %q", got)
	}
}

func TestToolRollbackNoHistory(t *testing.T) {
	fg := newFakeGitHub(t, demoReleaseFixture("1.0.0"))
	root := setupRollbackRepo(t, fg.srv.URL, "1.0.0")
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), fg.srv.URL)
	if code := cmdToolRollback([]string{"--config", cfgPath, "--dir", t.TempDir(), "demo"}); code == 0 {
		t.Fatal("没有更早的不同版本时 rollback 应失败")
	}
	if u := remoteToolUnit(t, origin, "demo"); u.Version != "1.0.0" {
		t.Fatalf("失败时不应改远端锁: %+v", u)
	}
}

func TestToolRollbackDryRunNoWrite(t *testing.T) {
	fg := newFakeGitHub(t, demoReleaseFixture("1.0.0", "2.0.0"))
	root := setupRollbackRepo(t, fg.srv.URL, "1.0.0", "2.0.0")
	binDir := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", binDir, fg.srv.URL)
	var code int
	out := captureStdout(t, func() {
		code = cmdToolRollback([]string{"--config", cfgPath, "--dir", binDir, "--dry-run", "demo"})
	})
	if code != 0 {
		t.Fatalf("dry-run 退出码 %d", code)
	}
	if !strings.Contains(out, "将回滚 demo: 2.0.0 -> 1.0.0") {
		t.Fatalf("dry-run 输出不对: %q", out)
	}
	if u := remoteToolUnit(t, origin, "demo"); u.Version != "2.0.0" {
		t.Fatalf("dry-run 不应改远端锁: %+v", u)
	}
	if _, err := os.Stat(filepath.Join(binDir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("dry-run 不应安装二进制: %v", err)
	}
}
