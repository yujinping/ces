package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAdoptReleaseDiscoversSourceTemplate(t *testing.T) {
	plat := currentPlatform()
	version := "1.2.3"
	bin := fakeBinary(version)
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "demo"), string(bin))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	asset := "demo-" + version + "-" + plat
	fg := newFakeGitHub(t, map[string]map[string][]byte{
		"v" + version: {asset: bin, "SHA256SUMS": sumsFor(map[string][]byte{asset: bin})},
	})

	root := t.TempDir()
	cfgDir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("[tools]\ngithub_api = \""+fg.srv.URL+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), fg.srv.URL)
	if code := cmdToolAdopt([]string{"--config", cfgPath, "demo", "--repo", "o/r"}); code != 0 {
		t.Fatalf("adopt 退出码 %d", code)
	}
	u := remoteToolUnit(t, origin, "demo")
	if u.Manager != "release" || u.Version != version || u.Install.Cmd != "demo" {
		t.Fatalf("adopt 字段不对: %+v", u)
	}
	if u.Source.Repo != "o/r" || u.Source.Tag != "v$VERSION" {
		t.Fatalf("source 不对: %+v", u.Source)
	}
	if u.Source.Asset != "demo-$VERSION-$OS-$ARCH" {
		t.Fatalf("asset 模板推断不对: %q", u.Source.Asset)
	}
	if u.Source.Sums != "SHA256SUMS" {
		t.Fatalf("sums 推断不对: %q", u.Source.Sums)
	}
}

func TestAdoptNpmInfersPackageFromPath(t *testing.T) {
	base := t.TempDir()
	binDir := filepath.Join(base, "bin")
	writeExecutable(t, filepath.Join(base, "lib", "node_modules", "@scope", "lint", "bin", "lint"), `echo "lint 1.2.3"`)
	// 通过软链指向 node_modules 里的真身（模拟 npm 全局安装）
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "lib", "node_modules", "@scope", "lint", "bin", "lint"), filepath.Join(binDir, "lint")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	if code := cmdToolAdopt([]string{"--config", cfgPath, "lint", "--check"}); code != 0 {
		t.Fatalf("adopt --check 退出码 %d", code)
	}
	if got := mustGit(t, origin, "ls-tree", "-r", "--name-only", "main"); strings.Contains(got, "lint.json") {
		t.Fatalf("--check 不应发布: %s", got)
	}
	if code := cmdToolAdopt([]string{"--config", cfgPath, "lint"}); code != 0 {
		t.Fatalf("adopt 退出码 %d", code)
	}
	u := remoteToolUnit(t, origin, "lint")
	if u.Manager != "npm" || u.Source.Package != "@scope/lint" || u.Version != "1.2.3" {
		t.Fatalf("npm 归类不对: %+v", u)
	}
}

func TestAdoptBrewInfersFormula(t *testing.T) {
	base := t.TempDir()
	binDir := filepath.Join(base, "bin")
	writeExecutable(t, filepath.Join(base, "Cellar", "jq", "1.7.0", "bin", "jq"), `echo "jq-1.7.0"`)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "Cellar", "jq", "1.7.0", "bin", "jq"), filepath.Join(binDir, "jq")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	if code := cmdToolAdopt([]string{"--config", cfgPath, "jq"}); code != 0 {
		t.Fatalf("adopt 退出码 %d", code)
	}
	u := remoteToolUnit(t, origin, "jq")
	if u.Manager != "brew" || u.Source.Formula != "jq" {
		t.Fatalf("brew 归类不对: %+v", u)
	}
}

func TestAdoptCheckPrintsJSON(t *testing.T) {
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "demo"), `echo "demo 2.0.0"`)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	out := captureStdout(t, func() {
		if code := cmdToolAdopt([]string{"--config", cfgPath, "--json", "demo", "--manager", "release", "--repo", "o/r", "--asset", "demo-$VERSION-$OS-$ARCH", "--sums", "SHA256SUMS"}); code != 0 {
			t.Fatalf("adopt --json 退出码 %d", code)
		}
	})
	var u Unit
	if err := json.Unmarshal([]byte(out), &u); err != nil {
		t.Fatalf("adopt --json 输出不是合法 JSON: %v\n%s", err, out)
	}
	if u.ID != "demo" || u.Version != "2.0.0" {
		t.Fatalf("输出 unit 不对: %+v", u)
	}
	if !strings.Contains(out, "source") {
		t.Fatalf("输出缺 source: %s", out)
	}
}

func TestAdoptCesDefaultsSelfUpdate(t *testing.T) {
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "ces"), `echo "ces 0.5.0"`)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	if code := cmdToolAdopt([]string{"--config", cfgPath, "--manager", "self", "ces"}); code != 0 {
		t.Fatalf("adopt ces 退出码 %d", code)
	}
	u := remoteToolUnit(t, origin, "ces")
	if u.ID != "ces" || u.Manager != "self" || u.Source.Repo != "yujinping/ces" {
		t.Fatalf("ces 默认字段不对: %+v", u)
	}
	if u.SelfUpdateCmd != "ces self update --version $VERSION" {
		t.Fatalf("ces 默认 self_update_cmd 不对: %q", u.SelfUpdateCmd)
	}
	if u.Version != "0.5.0" || u.Install.Cmd != "ces" {
		t.Fatalf("ces 字段不对: %+v", u)
	}
}
