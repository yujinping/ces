package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegisterToolDriversIncludesAllManagers(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1", "")
	registerToolDrivers(cfg)
	for _, m := range []string{"release", "npm", "brew", "self"} {
		if _, err := driverFor("tool", m); err != nil {
			t.Fatalf("manager %s 未注册: %v", m, err)
		}
	}
}

// npmStatefulBody 是带状态的假 npm：`i` 更新 NPM_STATE；`view` 故意失败，
// 用来确认 sync 不会对 npm 工具做 release 式的 artifacts 懒填充。
const npmStatefulBody = `
case "$1" in
  ls)
    echo "{\"dependencies\":{\"@scope/lint\":{\"version\":\"$(cat "$NPM_STATE")\",\"path\":\"/fake/lib/node_modules/@scope/lint\"}}}"
    ;;
  view)
    echo "unexpected npm view" >&2
    exit 1
    ;;
  i)
    echo "$@" >> "$NPM_LOG"
    echo "2.0.0" > "$NPM_STATE"
    ;;
esac
`

func setupNpmEnv(t *testing.T) (root, logPath, statePath string) {
	t.Helper()
	statePath = filepath.Join(t.TempDir(), "npm-state")
	if err := os.WriteFile(statePath, []byte("1.2.3"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NPM_STATE", statePath)
	logPath = filepath.Join(t.TempDir(), "npm.log")
	t.Setenv("NPM_LOG", logPath)
	writeFakeScript(t, "npm", npmStatefulBody)
	root = t.TempDir()
	u := Unit{
		Kind:    "tool",
		ID:      "lint",
		Manager: "npm",
		Source:  Source{Package: "@scope/lint"},
		Version: "2.0.0",
		Install: InstallSpec{Cmd: "lint"},
	}
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	return root, logPath, statePath
}

func TestToolStatusNpmReportsUpgrade(t *testing.T) {
	root, _, _ := setupNpmEnv(t)
	mustGit(t, root, "init", "-b", "main")
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	out := captureStdout(t, func() {
		if code := cmdToolStatus([]string{"--config", cfgPath, "--json"}); code != 1 {
			t.Fatalf("npm 落后时 status 应退出 1，实际 %d", code)
		}
	})
	var resp struct {
		Tools []toolStatusRow `json:"tools"`
		Drift bool            `json:"drift"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("status --json 输出不合法: %v\n%s", err, out)
	}
	if len(resp.Tools) != 1 {
		t.Fatalf("应有一行: %+v", resp)
	}
	row := resp.Tools[0]
	if row.Manager != "npm" || row.Expected != "2.0.0" || row.Actual != "1.2.3" || row.Action != "upgrade" {
		t.Fatalf("status 行不对: %+v", row)
	}
	if !resp.Drift {
		t.Fatal("应报告 drift")
	}
}

func TestToolSyncNpmInvokesNpmAndDoesNotResolve(t *testing.T) {
	root, logPath, _ := setupNpmEnv(t)
	mustGit(t, root, "init", "-b", "main")
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	dir := t.TempDir()
	if code := cmdSync([]string{"--root", root, "--only", "tools", "--dir", dir}); code != 0 {
		t.Fatalf("npm sync 退出码 %d", code)
	}
	logged, _ := os.ReadFile(logPath)
	if !strings.Contains(string(logged), "i -g @scope/lint@2.0.0") {
		t.Fatalf("sync 应调用 npm i -g，日志: %q", logged)
	}
	if code := cmdToolStatus([]string{"--config", cfgPath, "--json"}); code != 0 {
		t.Fatalf("同步后 status 应为 0，实际 %d", code)
	}
}

func TestToolStatusAndSyncBrewBlocked(t *testing.T) {
	writeFakeScript(t, "brew", fakeBrewBody)
	root := t.TempDir()
	u := Unit{
		Kind:    "tool",
		ID:      "jq",
		Manager: "brew",
		Source:  Source{Formula: "jq"},
		Version: "1.7.1",
		Install: InstallSpec{Cmd: "jq"},
	}
	if err := saveUnit(root, u); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "init", "-b", "main")
	t.Setenv("CES_CACHE", t.TempDir())
	t.Setenv("CES_STATE", t.TempDir())
	origin := makeOriginFromWorkspace(t, root)
	cfgPath := writeRepositoryUserConfig(t, origin, "main", t.TempDir(), "http://127.0.0.1:1")
	out := captureStdout(t, func() {
		if code := cmdToolStatus([]string{"--config", cfgPath, "--json"}); code != 1 {
			t.Fatalf("brew 版本落后 status 应退出 1，实际 %d", code)
		}
	})
	var resp struct {
		Tools []toolStatusRow `json:"tools"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("status --json 输出不合法: %v\n%s", err, out)
	}
	if len(resp.Tools) != 1 || resp.Tools[0].Action != "blocked" || !strings.Contains(resp.Tools[0].Detail, "brew upgrade jq") {
		t.Fatalf("brew 应 blocked 并给出 brew upgrade: %+v", resp.Tools)
	}
	if code := cmdSync([]string{"--root", root, "--only", "tools", "--dir", t.TempDir()}); code != 0 {
		t.Fatalf("brew blocked 不是错误，sync 应退出 0，实际 %d", code)
	}
}

func TestAssetNameTemplatize(t *testing.T) {
	cases := []struct {
		name, version, plat, want string
	}{
		{"demo-1.2.3-darwin-amd64", "1.2.3", "darwin-amd64", "demo-$VERSION-$OS-$ARCH"},
		{"rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz", "6.1.0", "darwin-amd64", "rust-anything-v$VERSION-$TRIPLE.tar.gz"},
		{"cdx-0.16.5-linux-arm64", "0.16.5", "linux-arm64", "cdx-$VERSION-$OS-$ARCH"},
	}
	for _, c := range cases {
		if got := templatizeAssetName(c.name, c.version, c.plat); got != c.want {
			t.Errorf("templatizeAssetName(%q, %s, %s) = %q，期望 %q", c.name, c.version, c.plat, got, c.want)
		}
	}
}

func TestPickAdoptAssetIgnoresChecksumAndOtherPlatforms(t *testing.T) {
	assets := []ghAsset{
		{Name: "rust-anything-v6.1.0-aarch64-apple-darwin.tar.gz"},
		{Name: "rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz"},
		{Name: "rust-anything-v6.1.0-x86_64-unknown-linux-gnu.tar.gz"},
		{Name: "SHA256SUMS"},
	}
	got, err := pickAdoptAsset(assets, "rust-anything", "6.1.0", "darwin-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if got != "rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz" {
		t.Fatalf("挑错资产: %q", got)
	}
}
