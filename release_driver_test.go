package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeGitHub 模拟 GitHub release API + sums + 资产下载。
type fakeGitHub struct {
	srv       *httptest.Server
	releases  map[string]map[string][]byte // tag -> asset name -> content
	downloads atomic.Int32
}

func (fg *fakeGitHub) bestTag() string {
	best := ""
	for tag := range fg.releases {
		if best == "" || compareVersion(strings.TrimPrefix(tag, "v"), strings.TrimPrefix(best, "v")) > 0 {
			best = tag
		}
	}
	return best
}

func newFakeGitHub(t *testing.T, releases map[string]map[string][]byte) *fakeGitHub {
	t.Helper()
	fg := &fakeGitHub{releases: releases}
	fg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasPrefix(path, "/repos/") && strings.HasSuffix(path, "/releases/latest"):
			// 最新 = 版本号最大的 tag
			fg.writeRelease(w, fg.bestTag())
		case strings.HasSuffix(path, "/releases/latest"):
			// github.com/<repo>/releases/latest 的网页跳转（不经过 API）
			http.Redirect(w, r, strings.TrimSuffix(path, "/latest")+"/tag/"+fg.bestTag(), http.StatusFound)
		case strings.Contains(path, "/releases/tags/"):
			fg.writeRelease(w, path[strings.Index(path, "/releases/tags/")+len("/releases/tags/"):])
		case strings.HasPrefix(path, "/dl/"):
			rest := strings.TrimPrefix(path, "/dl/")
			parts := strings.SplitN(rest, "/", 2)
			if len(parts) != 2 {
				http.NotFound(w, r)
				return
			}
			fg.serveAsset(w, parts[0], parts[1])
		case strings.Contains(path, "/releases/download/"):
			fg.downloads.Add(1)
			// /https://github.com/o/r/releases/download/<tag>/<name>
			idx := strings.LastIndex(path, "/")
			tag := path[:idx]
			tag = tag[strings.LastIndex(tag, "/")+1:]
			fg.serveAsset(w, tag, path[idx+1:])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fg.srv.Close)
	t.Setenv("CES_GH_WEB", fg.srv.URL)
	return fg
}

func (fg *fakeGitHub) writeRelease(w http.ResponseWriter, tag string) {
	assets, ok := fg.releases[tag]
	if !ok {
		http.NotFound(w, nil)
		return
	}
	var list []ghAsset
	for name := range assets {
		list = append(list, ghAsset{Name: name, URL: fg.srv.URL + "/dl/" + tag + "/" + name})
	}
	_ = json.NewEncoder(w).Encode(ghRelease{TagName: tag, Assets: list})
}

func (fg *fakeGitHub) serveAsset(w http.ResponseWriter, tag, name string) {
	assets, ok := fg.releases[tag]
	if !ok {
		http.NotFound(w, nil)
		return
	}
	b, ok := assets[name]
	if !ok {
		http.NotFound(w, nil)
		return
	}
	_, _ = w.Write(b)
}

func sumsFor(assets map[string][]byte) []byte {
	var sb strings.Builder
	for name, b := range assets {
		sum := sha256.Sum256(b)
		fmt.Fprintf(&sb, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return []byte(sb.String())
}

// fakeBinary 是一个可执行的 shell 脚本，--version 打印 "demo <version>"。
func fakeBinary(version string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\necho \"demo %s\"\n", version))
}

func demoUnit(version string) Unit {
	return Unit{
		Kind:    "tool",
		ID:      "demo",
		Manager: "release",
		Source: Source{
			Repo:  "o/r",
			Tag:   "v$VERSION",
			Asset: "demo-$VERSION-$OS-$ARCH.bin",
			Sums:  "SHA256SUMS",
		},
		Version: version,
		Install: InstallSpec{Cmd: "demo"},
	}
}

func testConfig(api, mirror string) config {
	cfg := defaultConfig()
	cfg.Tools.GithubAPI = api
	cfg.Tools.Mirror = mirror
	cfg.Tools.Dir = filepath.Join(os.TempDir(), "skillctl-test-bin")
	return cfg
}

func TestReleaseResolveLatest(t *testing.T) {
	plat := currentPlatform()
	mk := func(v string) map[string][]byte {
		bin := fakeBinary(v)
		name := "demo-" + v + "-" + plat + ".bin"
		return map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	}
	fg := newFakeGitHub(t, map[string]map[string][]byte{"v1.0.0": mk("1.0.0"), "v1.2.0": mk("1.2.0")})
	cfg := testConfig(fg.srv.URL, fg.srv.URL)
	drv := newReleaseDriver(cfg)

	u := demoUnit("")
	resolved, err := drv.Resolve(u, "")
	if err != nil {
		t.Fatalf("Resolve latest: %v", err)
	}
	if resolved.Version != "1.2.0" {
		t.Fatalf("期望最新版本 1.2.0，实际 %q", resolved.Version)
	}
	art, ok := resolved.Artifacts[plat]
	if !ok || art.Name != "demo-1.2.0-"+plat+".bin" {
		t.Fatalf("artifact 不对: %+v", resolved.Artifacts)
	}
	if len(art.SHA256) != 64 {
		t.Fatalf("sha256 不对: %q", art.SHA256)
	}
	// 指定版本走 tag 模板
	pinned, err := drv.Resolve(u, "1.0.0")
	if err != nil {
		t.Fatalf("Resolve 1.0.0: %v", err)
	}
	if pinned.Version != "1.0.0" || pinned.Artifacts[plat].Name != "demo-1.0.0-"+plat+".bin" {
		t.Fatalf("指定版本解析不对: %+v", pinned)
	}
}

func TestReleaseApplyVerifyAndCache(t *testing.T) {
	plat := currentPlatform()
	bin := fakeBinary("1.2.0")
	name := "demo-1.2.0-" + plat + ".bin"
	assets := map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	fg := newFakeGitHub(t, map[string]map[string][]byte{"v1.2.0": assets})
	cfg := testConfig(fg.srv.URL, fg.srv.URL)
	cfg.Tools.Dir = t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	drv := newReleaseDriver(cfg)

	u := demoUnit("1.2.0")
	u.Install.Dir = t.TempDir()
	resolved, err := drv.Resolve(u, "1.2.0")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	p, _ := drv.Probe(resolved)
	pl, err := drv.Plan(resolved, p)
	if err != nil || pl.Action != ActionInstall {
		t.Fatalf("Plan 应为 install: %+v %v", pl, err)
	}
	if err := drv.Apply(resolved, pl, ApplyOpts{}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := drv.Verify(resolved); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	after, _ := drv.Probe(resolved)
	if after.Version != "1.2.0" {
		t.Fatalf("安装后版本应为 1.2.0，实际 %q", after.Version)
	}
	pl2, _ := drv.Plan(resolved, after)
	if pl2.Action != ActionSkip {
		t.Fatalf("同版本应 skip，实际 %q", pl2.Action)
	}

	// 缓存命中：删掉安装目录重新装，不应再下载
	_ = os.Remove(filepath.Join(resolved.Install.Dir, "demo"))
	before := fg.downloads.Load()
	if err := drv.Apply(resolved, pl, ApplyOpts{}); err != nil {
		t.Fatalf("缓存 Apply: %v", err)
	}
	if fg.downloads.Load() != before {
		t.Fatalf("命中缓存时不应再下载（下载次数 %d -> %d）", before, fg.downloads.Load())
	}
}

func TestReleaseApplyRejectsTamperedAsset(t *testing.T) {
	plat := currentPlatform()
	bin := fakeBinary("1.2.0")
	name := "demo-1.2.0-" + plat + ".bin"
	assets := map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	fg := newFakeGitHub(t, map[string]map[string][]byte{"v1.2.0": assets})
	cfg := testConfig(fg.srv.URL, fg.srv.URL)
	cfg.Tools.Dir = t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	drv := newReleaseDriver(cfg)

	u := demoUnit("1.2.0")
	u.Install.Dir = t.TempDir()
	resolved, err := drv.Resolve(u, "1.2.0")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	// 先装好旧版本
	old := fakeBinary("1.0.0")
	oldPath := filepath.Join(u.Install.Dir, "demo")
	if err := os.WriteFile(oldPath, old, 0o755); err != nil {
		t.Fatal(err)
	}
	// 篡改服务器上的资产
	fg.releases["v1.2.0"][name] = fakeBinary("9.9.9")
	pl := Plan{Action: ActionUpgrade, To: "1.2.0"}
	if err := drv.Apply(resolved, pl, ApplyOpts{}); err == nil {
		t.Fatal("sha256 不匹配应失败")
	}
	got, _ := os.ReadFile(oldPath)
	if !bytes.Equal(got, old) {
		t.Fatalf("校验失败后原文件应保持不变，实际 %q", got)
	}
}

func TestReleaseApplyTarballWithTriple(t *testing.T) {
	plat := currentPlatform()
	bin := fakeBinary("2.0.0")
	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	name := "demo-2.0.0/triple-demo"
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(bin))}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(bin)
	_ = tw.Close()
	_ = gz.Close()

	assetName := "demo-2.0.0-" + triples[plat] + ".tar.gz"
	assets := map[string][]byte{assetName: tarBuf.Bytes(), "SHA256SUMS": sumsFor(map[string][]byte{assetName: tarBuf.Bytes()})}
	fg := newFakeGitHub(t, map[string]map[string][]byte{"v2.0.0": assets})
	cfg := testConfig(fg.srv.URL, fg.srv.URL)
	t.Setenv("CES_CACHE", t.TempDir())
	drv := newReleaseDriver(cfg)

	u := Unit{
		Kind: "tool", ID: "demo", Manager: "release",
		Source:  Source{Repo: "o/r", Tag: "v$VERSION", Asset: "demo-$VERSION-$TRIPLE.tar.gz", Sums: "SHA256SUMS"},
		Version: "2.0.0",
		Install: InstallSpec{Cmd: "demo", Dir: t.TempDir()},
	}
	// 注意：tarball 模板用 $TRIPLE，当前平台必须有对应三元组才可解析；无则跳过
	if triples[plat] == "" {
		t.Skip("当前平台没有 triple")
	}
	resolved, err := drv.Resolve(u, "2.0.0")
	if err != nil {
		t.Fatalf("Resolve tar.gz: %v", err)
	}
	if err := drv.Apply(resolved, Plan{Action: ActionInstall}, ApplyOpts{}); err != nil {
		t.Fatalf("Apply tar.gz: %v", err)
	}
	if err := drv.Verify(resolved); err != nil {
		t.Fatalf("Verify tar.gz: %v", err)
	}
}

func TestToolSyncEndToEnd(t *testing.T) {
	plat := currentPlatform()
	mk := func(version string) map[string][]byte {
		bin := fakeBinary(version)
		name := "demo-" + version + "-" + plat + ".bin"
		return map[string][]byte{name: bin, "SHA256SUMS": sumsFor(map[string][]byte{name: bin})}
	}
	fg := newFakeGitHub(t, map[string]map[string][]byte{"v1.0.0": mk("1.0.0"), "v2.0.0": mk("2.0.0")})
	t.Setenv("CES_CACHE", t.TempDir())

	root := t.TempDir()
	cfgDir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgText := fmt.Sprintf("[tools]\ngithub_api = %q\nmirror = %q\n", fg.srv.URL, fg.srv.URL)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	u := demoUnit("1.0.0")
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "init", "-b", "main")
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	installDir := t.TempDir()
	cfgPath := writeRepositoryUserConfig(t, origin, "main", installDir, fg.srv.URL)
	if code := cmdToolSync([]string{"--config", cfgPath, "--dir", installDir}); code != 0 {
		t.Fatalf("tool sync 退出码 %d", code)
	}
	got, err := os.ReadFile(filepath.Join(installDir, "demo"))
	if err != nil {
		t.Fatalf("未安装 demo: %v", err)
	}
	if !strings.Contains(string(got), "1.0.0") {
		t.Fatalf("安装内容不对: %q", got)
	}

	// 锁升到 2.0.0 → sync 升级
	u.Version = "2.0.0"
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	commitAndPushWorkspace(t, root, "bump to 2")
	if code := cmdToolSync([]string{"--config", cfgPath, "--dir", installDir}); code != 0 {
		t.Fatalf("升级 sync 退出码 %d", code)
	}
	got, _ = os.ReadFile(filepath.Join(installDir, "demo"))
	if !strings.Contains(string(got), "2.0.0") {
		t.Fatalf("应升级到 2.0.0: %q", got)
	}

	// 锁降回 1.0.0 → sync 降级（可升可降）
	u.Version = "1.0.0"
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	commitAndPushWorkspace(t, root, "rollback to 1")
	if code := cmdToolSync([]string{"--config", cfgPath, "--dir", installDir}); code != 0 {
		t.Fatalf("降级 sync 退出码 %d", code)
	}
	got, _ = os.ReadFile(filepath.Join(installDir, "demo"))
	if !strings.Contains(string(got), "1.0.0") {
		t.Fatalf("应降级到 1.0.0: %q", got)
	}
	// 备份文件存在
	if _, err := os.Stat(filepath.Join(installDir, "demo.bak-2.0.0")); err != nil {
		t.Fatalf("降级后应有备份 demo.bak-2.0.0: %v", err)
	}

	// status：一致退出 0
	if code := cmdToolStatus([]string{"--config", cfgPath, "--dir", installDir}); code != 0 {
		t.Fatalf("status 一致时应退出 0，实际 %d", code)
	}
	// status：锁改到 2.0.0 → drift 退出 1
	u.Version = "2.0.0"
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	commitAndPushWorkspace(t, root, "remote moves to 2")
	if code := cmdToolStatus([]string{"--config", cfgPath, "--dir", installDir}); code != 1 {
		t.Fatalf("status drift 应退出 1，实际 %d", code)
	}
}

func TestProbeIgnoresPathCopyInOtherDir(t *testing.T) {
	// 目标安装目录没有、但 PATH 里有同名工具：不应被当成“本目录已安装”而跳过安装。
	binDir := t.TempDir()
	bin := fakeBinary("1.2.0")
	if err := os.WriteFile(filepath.Join(binDir, "demo"), bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg := testConfig("http://127.0.0.1:1", "")
	drv := newReleaseDriver(cfg)

	u := demoUnit("1.2.0")
	u.Install.Dir = t.TempDir() // 另一个空目录
	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if p.Installed {
		t.Fatalf("目标目录为空时不应报告已安装: %+v", p)
	}
	pl, err := drv.Plan(u, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionInstall {
		t.Fatalf("应计划安装，实际 %q (%s)", pl.Action, pl.Reason)
	}
}

func TestPlanBlockedWhenManagedByNpm(t *testing.T) {
	// PATH 里的同名命令在 node_modules 下 → 判为 npm 托管，sync 不替换文件
	base := t.TempDir()
	npmDir := filepath.Join(base, "lib", "node_modules", "demo")
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(npmDir, "demo"), fakeBinary("1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", npmDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg := testConfig("http://127.0.0.1:1", "")
	drv := newReleaseDriver(cfg)
	u := demoUnit("1.2.0")
	u.Install.Dir = t.TempDir()
	p, err := drv.Probe(u)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if p.Manager != "npm" {
		t.Fatalf("应识别为 npm 托管，实际 %q (%s)", p.Manager, p.Path)
	}
	pl, err := drv.Plan(u, p)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Action != ActionBlocked {
		t.Fatalf("托管型应 blocked，实际 %q (%s)", pl.Action, pl.Reason)
	}
}

func TestFetchReleaseRateLimitHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(10*time.Minute).Unix()))
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for 1.2.3.4"}`))
	}))
	defer srv.Close()
	d := newReleaseDriver(testConfig(srv.URL, ""))
	_, err := d.fetchRelease("o/r", "")
	if err == nil || !strings.Contains(err.Error(), "限流") || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("403 应提示限流和自救办法: %v", err)
	}
}

func TestAuthorizeOnlySendsTokenToGitHubAPI(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "sekret")
	d := newReleaseDriver(defaultConfig())
	apiReq, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/o/r", nil)
	d.authorize(apiReq)
	if got := apiReq.Header.Get("Authorization"); got != "Bearer sekret" {
		t.Fatalf("api.github.com 应带 token: %q", got)
	}
	other, _ := http.NewRequest(http.MethodGet, "https://mirror.example/https://api.github.com/repos/o/r", nil)
	d.authorize(other)
	if got := other.Header.Get("Authorization"); got != "" {
		t.Fatalf("第三方镜像不该收到 token: %q", got)
	}
}

// Resolve 全程不应碰 api.github.com：latest 走 releases/latest 跳转，校验和走 releases/download。
func TestReleaseResolveDoesNotCallAPI(t *testing.T) {
	plat := currentPlatform()
	bin := fakeBinary("1.2.0")
	asset := "demo-1.2.0-" + plat + ".bin"
	var apiHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			apiHits.Add(1)
			w.WriteHeader(http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			http.Redirect(w, r, strings.TrimSuffix(r.URL.Path, "/latest")+"/tag/v1.2.0", http.StatusFound)
		case strings.Contains(r.URL.Path, "/releases/download/v1.2.0/SHA256SUMS"):
			_, _ = w.Write(sumsFor(map[string][]byte{asset: bin}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("CES_GH_WEB", srv.URL)
	drv := newReleaseDriver(testConfig(srv.URL, srv.URL))
	for _, want := range []string{"", "1.2.0"} {
		resolved, err := drv.Resolve(demoUnit(""), want)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", want, err)
		}
		if resolved.Version != "1.2.0" || resolved.Artifacts[plat].Name != asset {
			t.Fatalf("Resolve(%q) 不对: %+v", want, resolved)
		}
	}
	if apiHits.Load() != 0 {
		t.Fatalf("Resolve 不该打 api.github.com，实际 %d 次", apiHits.Load())
	}
}
