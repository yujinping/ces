# 改名 ces（Computer Environment Sync）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 CLI 从 `skills` / `skillctl` 改名为 `ces`（命令名、module、用户配置/缓存、环境变量、发布资产），技能仓库的数据契约（`skills.lock.d/`、`tools.lock.d/`、`config/skills/config.toml`、manifest）一律不动，发布 `v0.5.0`。

**Architecture:** 分四层推进：先改 CLI 自身状态（config / cache / pending / 临时前缀），再改命令名文案与自更新资产，再改构建与发布链路与 module，最后文档收口与版本号；每层各有测试钉住，彼此接口不重叠。发布与 GitHub 仓库改名作为最后的用户确认步骤。

**Tech Stack:** Go stdlib，现有 `BurntSushi/toml`，无新增依赖；shell 脚本与 GitHub Actions workflow 只改字符串。

**Spec:** `docs/spec-ces.md`

## Global Constraints

- 单包 `package main`，不新增第三方依赖。
- 所有写盘沿用「同目录 tmp + rename」；错误与输出中文风格不变（`fail(err)` 退出 2，`--check` 有差异退出 1）。
- **不动的数据契约**：`skills.lock.d/`、`tools.lock.d/`、`skills/<name>/`、`config/skills/config.toml`、`.skills-manifest.json`、`.tools-manifest.json`；`--only skills|tools` 的取值 `skills` 也不改。
- 不保留旧名兼容：不读 `SKILLS_*`、不读 `~/.config/skills`、不读 `~/.cache/skills`、不读 `config/skillctl/config.toml`。
- Windows 必须能编译（`GOOS=windows GOARCH=amd64 go build`）。
- 不提交 `_research/`、`docs/design-v2.md`。
- 改动期间每个提交后 `go test ./...` 必须绿。

## Review Focus

- 设了旧的 `SKILLS_CONFIG` / `SKILLS_CACHE` / `SKILLS_NO_SELF_UPDATE`：不应再生效，`ces` 只认 `CES_*`（Task 1：`TestDefaultUserConfigPathDefaultsToCes`、`TestCesCacheDirPrefersCesEnv`、`TestAutoSelfUpdateIgnoresLegacyEnv`）。
- 用户旧目录 `~/.config/skills/config.toml` 或仓库里 `config/skillctl/config.toml`：`ces` 不应读取，只认新路径与 `config/skills/config.toml`（Task 1：`TestDefaultUserConfigPathDefaultsToCes`、`TestLoadConfigIgnoresLegacySkillctlPath`）。
- staging 目录 `.ces-new-*`：`ignoredName` 必须忽略 `.ces-` 前缀，否则哈希把临时目录算进去或残留文件被当技能（Task 1：`TestIgnoredNameSkipsCesStaging`）。
- 自更新资产名 `ces-<os>-<arch>`（Windows `.exe`）、`install.sh` 下载名、`release.yml` 产物名三处必须一致，否则 404（Task 2：`TestSelfUpdateAssetName`；Task 3：`TestReleasePipelineUsesCes`）。
- `skills.lock.d/`、`tools.lock.d/`、`config/skills/config.toml`、`.skills-manifest.json`：改名后仍必须出现在 usage 与解析路径里，不能一起换成 `ces.*`（Task 1：`TestLoadConfigStillReadsSkillsRepoConfig`；Task 2：`TestUsageUsesCesCommandName`）。

---

### Task 1: CLI 状态路径与环境变量改 `ces`

**Files:**
- Modify: `config.go`（`defaultUserConfigPath`、`skillsCacheDir`→`cesCacheDir`、`ghAPI`、`ghMirror`、`loadConfig` 删 `config/skillctl` 回退）
- Modify: `gitops.go`（`CES_CACHE`、`ces/mirrors` 两处）
- Modify: `pending.go`（`.git/ces-pending`）
- Modify: `lock.go`（`.ces-new-*`、`*.ces-old`、`ignoredName` 前缀 `.ces-`）
- Modify: `app.go`、`sync.go`（`os.MkdirTemp("", "ces-")`）
- Modify: `self_update.go`（`CES_NO_SELF_UPDATE`、`cesCacheDir()`、`os.CreateTemp(dir, ".ces-new-*")`）
- Modify: `release_driver.go`（`cesCacheDir()`、`.ces-write-test-*`）
- Test: `config_test.go`、`lock_test.go`、`tool_upgrade_test.go`、`release_driver_test.go`、`self_update_test.go`

**Interfaces:**
- Produces: `func cesCacheDir() string`（读 `CES_CACHE`，缺省 `os.UserCacheDir()/ces`）；环境变量 `CES_CONFIG` / `CES_CACHE` / `CES_GH_API` / `CES_GH_MIRROR` / `CES_NO_SELF_UPDATE`；pending 目录名 `ces-pending`；staging 前缀 `.ces-`
- Consumes: 无

- [ ] **Step 1: 写失败测试**

`config_test.go`（补 `os`/`path/filepath`/`strings` import）：

```go
func TestDefaultUserConfigPath(t *testing.T) {
	t.Setenv("CES_CONFIG", "~/custom-ces.toml")
	got := defaultUserConfigPath()
	if got == "" || strings.Contains(got, "~") {
		t.Fatalf("CES_CONFIG 未展开: %q", got)
	}
}

func TestDefaultUserConfigPathDefaultsToCes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CES_CONFIG", "")
	t.Setenv("SKILLS_CONFIG", "~/legacy-skills.toml")
	want := filepath.Join(home, ".config", "ces", "config.toml")
	if got := defaultUserConfigPath(); got != want {
		t.Fatalf("默认配置路径 = %q，想要 %q", got, want)
	}
}

func TestCesCacheDirPrefersCesEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CES_CACHE", dir)
	if got := cesCacheDir(); got != dir {
		t.Fatalf("CES_CACHE 未生效: %q", got)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CES_CACHE", "")
	t.Setenv("SKILLS_CACHE", filepath.Join(home, "legacy"))
	got := cesCacheDir()
	if strings.HasSuffix(filepath.ToSlash(got), "/legacy") || !strings.HasSuffix(filepath.ToSlash(got), "/ces") {
		t.Fatalf("缓存目录 = %q，想要 .../ces 且忽略 SKILLS_CACHE", got)
	}
}

func TestLoadConfigStillReadsSkillsRepoConfig(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[install]\ndir = \"/kept\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Install.Dir != "/kept" {
		t.Fatalf("config/skills/config.toml 应保持不变: %+v", cfg.Install)
	}
}

func TestLoadConfigIgnoresLegacySkillctlPath(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "config", "skillctl")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "config.toml"), []byte("[install]\ndir = \"/legacy\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Install.Dir == "/legacy" {
		t.Fatalf("不应再读 config/skillctl/config.toml: %+v", cfg.Install)
	}
}
```

`lock_test.go` 追加：

```go
func TestIgnoredNameSkipsCesStaging(t *testing.T) {
	for _, name := range []string{".ces-new-123", ".ces-old"} {
		if !ignoredName(name) {
			t.Fatalf("%q 应被忽略", name)
		}
	}
}
```

其余测试只把环境变量与路径换成新名：`release_driver_test.go`、`self_update_test.go`、`tool_upgrade_test.go` 里的 `SKILLS_CACHE` → `CES_CACHE`；`self_update_test.go` 的 `SKILLS_NO_SELF_UPDATE` → `CES_NO_SELF_UPDATE`（含断言消息）；`tool_upgrade_test.go` 两处 `.git/skillctl-pending` → `.git/ces-pending`。

`self_update_test.go` 追加（证明旧环境变量不再生效）：

```go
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
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `go test ./... 2>&1 | tail -20`
Expected: 编译失败（`undefined: cesCacheDir`）或断言失败（默认路径仍是 `~/.config/skills`、pending 目录仍是 `skillctl-pending`）。

- [ ] **Step 3: 实现**

- `config.go`：`defaultUserConfigPath` 读 `CES_CONFIG`，默认 `~/.config/ces/config.toml`；`skillsCacheDir` 改名 `cesCacheDir`，读 `CES_CACHE`，缺省 `filepath.Join(base, "ces")`；`ghAPI` 读 `CES_GH_API`；`ghMirror` 读 `CES_GH_MIRROR`；`loadConfig` 删掉 `config/skillctl/config.toml` 回退块；注释同步。
- `gitops.go`：`SKILLS_CACHE` → `CES_CACHE`；`"skills", "mirrors"` → `"ces", "mirrors"`（两处）。
- `pending.go`：`filepath.Join(gitDir, "ces-pending")`，注释同步。
- `lock.go`：`os.MkdirTemp(parent, ".ces-new-")`、`dst + ".ces-old"`、`strings.HasPrefix(name, ".ces-")`。
- `app.go` / `sync.go`：`os.MkdirTemp("", "ces-")`。
- `self_update.go`：`CES_NO_SELF_UPDATE`（两处）；`selfUpdateCachePath` 用 `cesCacheDir()`；`os.CreateTemp(dir, ".ces-new-*")`。
- `release_driver.go`：两处 `skillsCacheDir()` → `cesCacheDir()`；`os.CreateTemp(dir, ".ces-write-test-*")`。

- [ ] **Step 4: 跑测试确认 PASS**

Run: `gofmt -l . && go vet ./... && go test ./... 2>&1 | tail -5`
Expected: gofmt 无输出，vet 通过，`ok github.com/yujinping/skillctl`（module 尚未改名）。

- [ ] **Step 5: 提交**

```bash
git add -A && git commit -m "refactor: CLI 状态路径与环境变量改 ces"
```

---

### Task 2: 命令名、文案、自更新资产与自登记

**Files:**
- Modify: `main.go`（`usageText`、`version` 输出、首行注释）
- Modify: `self_update.go`（`selfUpdateRepo`、`selfUpdateAssetName`、提示文案、用法）
- Modify: `tool_adopt.go`（`cmdName == "ces"`、默认 `self_update_cmd`、用法）
- Modify: `add.go`、`self.go`、`tool.go`、`tool_rollback.go`、`tool_sync.go`、`init.go`、`sync.go`、`skill_driver.go`、`gitops.go`、`sync_only.go`（文案里的 `skills xxx` → `ces xxx`）
- Modify: `registry.go`（`User-Agent: ces/<version>`）
- Test: `self_update_test.go`、`tool_adopt_test.go`、`main_test.go`（新建）

**Interfaces:**
- Produces: `selfUpdateAssetName(goos, goarch) string` 返回 `ces-<os>-<arch>[.exe]`；`selfUpdateRepo = "yujinping/ces"`；`cmdToolAdopt` 对 `cmdName == "ces"` 的默认值
- Consumes: Task 1 的 `cesCacheDir`

- [ ] **Step 1: 写失败测试**

`self_update_test.go`：`TestSelfUpdateAssetName` 期望改为 `ces-darwin-arm64`、`ces-linux-amd64`、`ces-windows-amd64.exe`。

`tool_adopt_test.go`：原 `TestAdoptSkillsDefaultsSelfUpdate` 改名并改数据：

```go
func TestAdoptCesDefaultsSelfUpdate(t *testing.T) {
	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "ces"), `echo "ces 0.5.0"`)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	if code := cmdToolAdopt([]string{"--root", root, "--manager", "self", "ces"}); code != 0 {
		t.Fatalf("adopt ces 退出码 %d", code)
	}
	units, err := loadToolsDir(root)
	if err != nil || len(units) != 1 {
		t.Fatalf("未生成 ces 锁: %v %+v", err, units)
	}
	u := units[0]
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
```

`main_test.go`（新建）：

```go
package main

import (
	"strings"
	"testing"
)

func TestUsageUsesCesCommandName(t *testing.T) {
	for _, want := range []string{"ces init", "ces add", "ces update", "ces sync", "ces tool", "ces self"} {
		if !strings.Contains(usageText, want) {
			t.Fatalf("usageText 缺少 %q", want)
		}
	}
	if strings.Contains(usageText, "skills init") || strings.Contains(usageText, "skills sync") {
		t.Fatalf("usageText 仍出现旧命令名 skills")
	}
	for _, keep := range []string{"skills.lock.d/", "tools.lock.d/", ".skills-manifest.json"} {
		if !strings.Contains(usageText, keep) {
			t.Fatalf("数据契约 %q 不应被改名", keep)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `go test ./... -run 'TestSelfUpdateAssetName|TestAdoptCes|TestUsageUsesCes' -v 2>&1 | tail -20`
Expected: 三个测试均 FAIL（资产名仍是 `skills-*`、adopt 仍按 `skills` 特判、usage 仍是 `skills ...`）。

- [ ] **Step 3: 实现**

- `main.go`：`usageText` 中所有命令行名 → `ces`；说明里 `skills tool sync` / `skills sync` / `skills self update` / `skills tool rollback` → `ces ...`；`fmt.Printf("ces %s\n", version)`；首行注释改 `ces`。
- `self_update.go`：`selfUpdateRepo = "yujinping/ces"`；`selfUpdateAssetName` 拼 `"ces-" + goos + "-" + goarch`；`已更新 skills ...`→`已更新 ces ...`；`提示: 检查/自动更新/已自动更新 skills ...` → `ces`；用法 `用法: ces self update ...`。
- `tool_adopt.go`：`if cmdName == "ces"`；默认 `u.SelfUpdateCmd = "ces self update --version $VERSION"`；用法行 → `ces tool adopt ...`。
- 其余文案：`add.go`（用法 + migrate 提示）、`self.go`、`tool.go`、`tool_rollback.go`、`tool_sync.go`（`与 ces sync 共用`）、`init.go`、`sync.go`（`重跑 ces sync`）、`skill_driver.go`（`先运行 ces update` ×3）、`gitops.go`（`ces add --path`）、`sync_only.go` 注释。
- `registry.go`：`req.Header.Set("User-Agent", "ces/"+version)`。

- [ ] **Step 4: 跑测试确认 PASS**

Run: `go test ./... 2>&1 | tail -5`
Expected: `ok github.com/yujinping/skillctl`（module 尚未改名）。

- [ ] **Step 5: 提交**

```bash
git add -A && git commit -m "refactor: 命令名改为 ces，自更新资产 ces-*"
```

---

### Task 3: 构建、安装、发布链路与 module

**Files:**
- Modify: `go.mod`（`module github.com/yujinping/ces`）
- Modify: `Makefile`（`BIN := bin/ces`、`install`、`release`）
- Modify: `install.sh`（`REPO`、资产名、安装目标）
- Modify: `.github/workflows/release.yml`（产物名与上传路径）
- Modify: `e2e.sh`（`BIN`、`WORK`、`CES_CACHE`、`~/.config/ces`）
- Test: `main_test.go`（追加）

**Interfaces:**
- Produces: 构建产物 `bin/ces`；release 资产 `ces-<os>-<arch>`；`dist/ces-*`
- Consumes: Task 2 的资产命名

- [ ] **Step 1: 写失败测试**

`main_test.go` 追加：

```go
func TestReleasePipelineUsesCes(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", path, err)
		}
		return string(b)
	}
	cases := []struct{ file, want string }{
		{"go.mod", "module github.com/yujinping/ces"},
		{"Makefile", "BIN := bin/ces"},
		{"Makefile", "dist/ces-"},
		{"install.sh", `REPO="yujinping/ces"`},
		{"install.sh", `asset="ces-$os-$arch"`},
		{"install.sh", `mv "$tmp" "$BIN_DIR/ces"`},
		{".github/workflows/release.yml", `out="ces-`},
		{"e2e.sh", "/bin/ces"},
		{"e2e.sh", "CES_CACHE"},
		{"e2e.sh", ".config/ces"},
	}
	for _, c := range cases {
		if !strings.Contains(read(c.file), c.want) {
			t.Fatalf("%s 缺少 %q", c.file, c.want)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认 FAIL**

Run: `go test ./... -run TestReleasePipelineUsesCes -v 2>&1 | tail -10`
Expected: FAIL，`go.mod 缺少 "module github.com/yujinping/ces"`。

- [ ] **Step 3: 实现**

- `go.mod`：`module github.com/yujinping/ces`。
- `Makefile`：`BIN := bin/ces`；`install` 目标 `install -m 0755 $(BIN) "$(BIN_DIR)/ces"` 并执行 `"$(BIN_DIR)/ces" --version`；`release` 循环产出 `dist/ces-$$os-$$arch$$ext` 并 echo。
- `install.sh`：`REPO="yujinping/ces"`；`asset="ces-$os-$arch"`；`mv "$tmp" "$BIN_DIR/ces"`；提示文案 `$BIN_DIR/ces`。
- `.github/workflows/release.yml`：`out="ces-${{ matrix.goos }}-${{ matrix.goarch }}${ext}"`；`files` 里 `dist/ces-*`。
- `e2e.sh`：`BIN="${BIN:-.../bin/ces}"`；`WORK="${WORK:-$(mktemp -d /tmp/ces-e2e.XXXXXX)}"`；`export CES_CACHE="$WORK/cache"`；`mkdir -p "$HOME/.config/ces"`；两处 `$HOME/.config/skills/config.toml` → `$HOME/.config/ces/config.toml`。

- [ ] **Step 4: 跑测试确认 PASS**

Run: `go test ./... 2>&1 | tail -3 && make build && ./bin/ces help | head -5 && ./e2e.sh 2>&1 | tail -5`
Expected: 测试 ok；`bin/ces` 构建成功；help 以 `ces —` 开头；e2e 末行 `全部通过（工作目录 /tmp/ces-e2e....）`。

- [ ] **Step 5: 提交**

```bash
git add -A && git commit -m "build: module 与安装/发布链路改为 ces"
```

---

### Task 4: 文档收口与 `v0.5.0`

**Files:**
- Modify: `README.md`、`docs/usage.md`、`docs/repo-setup.md`、`docs/registry.md`、`docs/spec-tools.md`
- Modify: `docs/spec-stage4.md`、`docs/plan-stage4.md`、`docs/plan-tools.md`（只加历史注记）
- Modify: `main.go`（`version = "0.5.0"`）

**Interfaces:**
- Consumes: Task 1–3 的最终命名

- [ ] **Step 1: 改 README 与 docs**

- 命令名 `skills <cmd>` → `ces <cmd>`；`~/.config/skills/config.toml` → `~/.config/ces/config.toml`；`SKILLS_*` → `CES_*`；`~/.cache/skills` → `~/.cache/ces`。
- README 顶部：`# ces`，说明仓库/可执行文件均为 `ces`；安装 URL 改 `https://raw.githubusercontent.com/yujinping/ces/main/install.sh`；`go install github.com/yujinping/ces@latest`；`tools.lock.d/ces.json` 示例（`id: "ces"`、`source.repo: "yujinping/ces"`、`install.cmd: "ces"`、`self_update_cmd: "ces self update --version $VERSION"`）；加一句「v0.5.0 起命令名由 `skills` 改为 `ces`，`skills.lock.d/` 等数据契约不变」。
- 保留 `skills.lock.d/`、`tools.lock.d/`、`skills/<name>/`、`config/skills/config.toml`、`.skills-manifest.json` 原样。
- `docs/spec-tools.md`：`.skillctl/pending/<id>.json` → `.git/ces-pending/<id>.json`。
- 三个历史文档顶部各加：`> 历史文档：v0.4.0 及之前的命令名为 \`skills\`、仓库名 \`skillctl\`。`

- [ ] **Step 2: 改版本号**

`main.go`：`var version = "0.5.0"`（注释保持「须与最新 tag 一致」）。

- [ ] **Step 3: 验证**

Run: `go build -o bin/ces . && ./bin/ces --version && grep -rn 'skills init\|skills sync\|SKILLS_CONFIG\|SKILLS_CACHE\|~/.config/skills' README.md docs/usage.md docs/repo-setup.md docs/registry.md docs/spec-tools.md | grep -v 历史`
Expected: 输出 `ces 0.5.0`；grep 无输出（历史文档与数据契约除外）。

- [ ] **Step 4: 全量验证**

Run: `gofmt -l . && go vet ./... && go test ./... 2>&1 | tail -3 && GOOS=windows GOARCH=amd64 go build -o /tmp/ces-win.exe . && ./e2e.sh 2>&1 | tail -3`
Expected: 全绿，e2e `全部通过`。

- [ ] **Step 5: 提交**

```bash
git add -A && git commit -m "docs: ces 文档收口与 v0.5.0"
```

---

### Task 5: 发布 `v0.5.0` 与一次性迁移（需用户确认）

**Files:** 无（远程与用户环境操作）

- [ ] **Step 1: 确认后推送并改名**

```bash
git push origin main
gh repo rename ces --repo yujinping/skillctl   # GitHub 自动重定向旧 URL
git remote set-url origin https://github.com/yujinping/ces.git
git tag v0.5.0 && git push origin v0.5.0
gh run watch "$(gh run list --workflow release --limit 1 --json databaseId -q '.[0].databaseId')"
gh release view v0.5.0 --json assets -q '.assets[].name'
```

Expected: release 资产 `ces-darwin-amd64`、`ces-darwin-arm64`、`ces-linux-amd64`、`ces-linux-arm64`、`ces-windows-amd64.exe`、`checksums.txt`、`install.sh`。

- [ ] **Step 2: 本机迁移**

```bash
mkdir -p ~/.config/ces && mv ~/.config/skills/config.toml ~/.config/ces/config.toml
rm -rf ~/.config/skills ~/.cache/skills ~/.local/bin/skills
sh install.sh                     # -> ~/.local/bin/ces
ces --version                     # ces 0.5.0
ces self update --check; echo $?  # 0
```

- [ ] **Step 3: 技能仓库自身登记改名**

```bash
cd <skills-repo>
git mv tools.lock.d/skills.json tools.lock.d/ces.json   # 改 id/install.cmd/source.repo/self_update_cmd
ces sync
```

- [ ] **Step 4: 真实 release 自更新验收**

临时目录构建 `-X main.version=0.4.0` 的目录副本，`ces self update --check` 退出 1、`ces self update --version 0.5.0` 替换后 `ces --version` 输出 `0.5.0`。
