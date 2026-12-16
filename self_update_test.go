package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeSelfTestConfig(t *testing.T, api string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[tools]\ngithub_api = \"" + api + "\"\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func sha256Of(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func selfReleaseFixture(version string, bin []byte) map[string]map[string][]byte {
	asset := selfUpdateAssetName(runtime.GOOS, runtime.GOARCH)
	return map[string]map[string][]byte{
		"v" + version: {
			asset:           bin,
			"checksums.txt": sumsFor(map[string][]byte{asset: bin}),
		},
	}
}

func TestSelfUpdateAssetName(t *testing.T) {
	if got := selfUpdateAssetName("darwin", "arm64"); got != "skills-darwin-arm64" {
		t.Fatalf("darwin arm64 资产名不对: %q", got)
	}
	if got := selfUpdateAssetName("linux", "amd64"); got != "skills-linux-amd64" {
		t.Fatalf("linux amd64 资产名不对: %q", got)
	}
	if got := selfUpdateAssetName("windows", "amd64"); got != "skills-windows-amd64.exe" {
		t.Fatalf("windows amd64 资产名不对: %q", got)
	}
}

func TestResolveSelfUpdateFindsAssetAndSum(t *testing.T) {
	bin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", bin))
	cfg := testConfig(fg.srv.URL, "")
	info, err := resolveSelfUpdate(cfg, "0.3.0", "")
	if err != nil {
		t.Fatalf("resolveSelfUpdate: %v", err)
	}
	if info.Latest != "9.9.9" || !info.Update || info.Current != "0.3.0" {
		t.Fatalf("info 不对: %+v", info)
	}
	asset := selfUpdateAssetName(runtime.GOOS, runtime.GOARCH)
	if info.Asset != asset || info.SHA256 != sha256Of(bin) {
		t.Fatalf("资产或校验和不对: %+v", info)
	}
	if !strings.Contains(info.URL, "/dl/v9.9.9/"+asset) {
		t.Fatalf("资产 URL 不对: %q", info.URL)
	}
}

func TestResolveSelfUpdateMissingAssetOrSums(t *testing.T) {
	bin := []byte("bin")
	asset := selfUpdateAssetName(runtime.GOOS, runtime.GOARCH)

	noAsset := newFakeGitHub(t, map[string]map[string][]byte{
		"v9.9.9": {"checksums.txt": sumsFor(map[string][]byte{asset: bin})},
	})
	if _, err := resolveSelfUpdate(testConfig(noAsset.srv.URL, ""), "0.3.0", ""); err == nil {
		t.Fatal("缺少平台资产时应报错")
	}

	noSums := newFakeGitHub(t, map[string]map[string][]byte{
		"v9.9.9": {asset: bin},
	})
	if _, err := resolveSelfUpdate(testConfig(noSums.srv.URL, ""), "0.3.0", ""); err == nil {
		t.Fatal("缺少 checksums.txt 时应报错")
	}

	badSum := newFakeGitHub(t, map[string]map[string][]byte{
		"v9.9.9": {asset: bin, "checksums.txt": []byte(strings.Repeat("0", 64) + "  other-file\n")},
	})
	if _, err := resolveSelfUpdate(testConfig(badSum.srv.URL, ""), "0.3.0", ""); err == nil {
		t.Fatal("checksums.txt 没有目标资产时应报错")
	}
}

func TestApplySelfUpdateReplacesTarget(t *testing.T) {
	bin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bin)
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := selfUpdateInfo{Current: "0.3.0", Latest: "9.9.9", Asset: "skills-test", URL: srv.URL, SHA256: sha256Of(bin)}
	if err := applySelfUpdate(target, info, srv.Client()); err != nil {
		t.Fatalf("applySelfUpdate: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(bin) {
		t.Fatalf("target 未替换: %q", got)
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("替换后应可执行，mode=%v", fi.Mode().Perm())
	}
}

func TestApplySelfUpdateRejectsTampered(t *testing.T) {
	good := []byte("good")
	bad := []byte("tampered")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bad)
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(target, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	info := selfUpdateInfo{Current: "0.3.0", Latest: "9.9.9", Asset: "skills-test", URL: srv.URL, SHA256: sha256Of(good)}
	if err := applySelfUpdate(target, info, srv.Client()); err == nil {
		t.Fatal("sha256 不匹配应报错")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old-binary" {
		t.Fatalf("校验失败后原文件应保持不变: %q", got)
	}
}

func TestRunSelfUpdateCheckExitCodes(t *testing.T) {
	bin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fgNew := newFakeGitHub(t, selfReleaseFixture("9.9.9", bin))
	cfgNew := writeSelfTestConfig(t, fgNew.srv.URL)
	exe := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	captureStdout(t, func() {
		if code := runSelfUpdate(selfUpdateRequest{Check: true, Config: cfgNew, Exe: exe, NoExec: true}); code != 1 {
			t.Fatalf("有更新时 --check 应退出 1，实际 %d", code)
		}
		if code := runSelfUpdate(selfUpdateRequest{Config: cfgNew, Check: true, Exe: exe, NoExec: true, JSON: true}); code != 1 {
			t.Fatalf("有更新时 --check --json 应退出 1，实际 %d", code)
		}
	})

	fgSame := newFakeGitHub(t, selfReleaseFixture(strings.TrimPrefix(version, "v"), bin))
	cfgSame := writeSelfTestConfig(t, fgSame.srv.URL)
	captureStdout(t, func() {
		if code := runSelfUpdate(selfUpdateRequest{Check: true, Config: cfgSame, Exe: exe, NoExec: true}); code != 0 {
			t.Fatalf("已最新时 --check 应退出 0，实际 %d", code)
		}
		// 指定与当前相同的版本：不替换、不死循环
		if code := runSelfUpdate(selfUpdateRequest{Version: version, Config: cfgSame, Exe: exe, NoExec: true}); code != 0 {
			t.Fatalf("同版本 --version 应退出 0，实际 %d", code)
		}
	})
	got, _ := os.ReadFile(exe)
	if string(got) != "old" {
		t.Fatalf("同版本不应替换文件: %q", got)
	}
}

func TestRunSelfUpdateForceVersionReplaces(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfgPath := writeSelfTestConfig(t, fg.srv.URL)
	exe := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	captureStdout(t, func() {
		if code := runSelfUpdate(selfUpdateRequest{Version: "9.9.9", Config: cfgPath, Exe: exe, NoExec: true}); code != 0 {
			t.Fatalf("runSelfUpdate 退出码 %d", code)
		}
	})
	got, _ := os.ReadFile(exe)
	if string(got) != string(newBin) {
		t.Fatalf("指定版本应替换二进制: %q", got)
	}
}

func TestCmdSelfRejectsUnknownSubcommand(t *testing.T) {
	if code := cmdSelf([]string{"nope"}); code != 2 {
		t.Fatalf("未知 self 子命令应退出 2，实际 %d", code)
	}
	if code := cmdSelf(nil); code != 2 {
		t.Fatalf("空 self 子命令应退出 2，实际 %d", code)
	}
}

func writeOldSelfExe(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "skills")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestAutoSelfUpdateDailySkipsFreshCache(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	exe := writeOldSelfExe(t)
	cfg := testConfig("http://127.0.0.1:1", "")
	cfg.Tools.SelfUpdate = "daily"
	now := time.Now()
	writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Add(-time.Hour).Format(time.RFC3339)})
	if autoSelfUpdate(cfg, exe, now) {
		t.Fatal("daily 缓存未过期时不应更新")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old" {
		t.Fatalf("不应替换二进制: %q", got)
	}
}

func TestAutoSelfUpdateDailyAppliesAndWritesCache(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	newBin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfg := testConfig(fg.srv.URL, "")
	cfg.Tools.SelfUpdate = "daily"
	exe := writeOldSelfExe(t)
	now := time.Now()
	writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Add(-25 * time.Hour).Format(time.RFC3339)})
	if !autoSelfUpdate(cfg, exe, now) {
		t.Fatal("缓存过期且有新版应自动更新")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != string(newBin) {
		t.Fatalf("应替换为发行版二进制: %q", got)
	}
	c, ok := readSelfUpdateCache()
	if !ok || c.Latest != "9.9.9" || c.CheckedAt == "" {
		t.Fatalf("应写入缓存: %+v %v", c, ok)
	}
}

func TestAutoSelfUpdateDisabledByEnv(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_NO_SELF_UPDATE", "1")
	newBin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfg := testConfig(fg.srv.URL, "")
	cfg.Tools.SelfUpdate = "always"
	exe := writeOldSelfExe(t)
	if autoSelfUpdate(cfg, exe, time.Now()) {
		t.Fatal("CES_NO_SELF_UPDATE 应关闭自动更新")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old" {
		t.Fatalf("不应替换二进制: %q", got)
	}
}

func TestAutoSelfUpdateAlwaysIgnoresFreshCache(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	newBin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfg := testConfig(fg.srv.URL, "")
	cfg.Tools.SelfUpdate = "always"
	exe := writeOldSelfExe(t)
	now := time.Now()
	writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Format(time.RFC3339)})
	if !autoSelfUpdate(cfg, exe, now) {
		t.Fatal("always 模式应忽略新鲜缓存")
	}
}

func TestAutoSelfUpdateErrorThrottledDaily(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cfg := testConfig(srv.URL, "")
	cfg.Tools.SelfUpdate = "daily"
	exe := writeOldSelfExe(t)
	now := time.Now()
	captureStdout(t, func() {
		if autoSelfUpdate(cfg, exe, now) {
			t.Fatal("API 失败不应更新")
		}
	})
	c, ok := readSelfUpdateCache()
	if !ok || c.CheckedAt == "" {
		t.Fatalf("失败后也应写 checked_at 防重试风暴: %+v %v", c, ok)
	}
	if c.Latest != "" {
		t.Fatalf("失败时 latest 应为空: %+v", c)
	}
}

func TestMaybeAutoSelfUpdateSkipsDryRun(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	newBin := []byte("#!/bin/sh\necho skills 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	content := "[tools]\ngithub_api = \"" + fg.srv.URL + "\"\nself_update = \"always\"\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, updated := maybeAutoSelfUpdate([]string{"--config", cfgPath, "--dry-run"}); updated {
		t.Fatal("--dry-run 不应触发自动更新")
	}
}

func TestAutoSelfUpdateIgnoresLegacyEnv(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("SKILLS_NO_SELF_UPDATE", "1")
	newBin := []byte("#!/bin/sh\necho ces 9.9.9\n")
	fg := newFakeGitHub(t, selfReleaseFixture("9.9.9", newBin))
	cfg := testConfig(fg.srv.URL, "")
	cfg.Tools.SelfUpdate = "always"
	exe := writeOldSelfExe(t)
	if !autoSelfUpdate(cfg, exe, time.Now()) {
		t.Fatal("旧的 SKILLS_NO_SELF_UPDATE 不应再关闭自动更新")
	}
}
