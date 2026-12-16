# Stage 4 闭环 Implementation Plan

> 历史文档：v0.4.0 及之前的命令名为 `skills`、仓库名 `skillctl`。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 补齐自更新、rollback、`skills init` 与自身登记，完成 tools 同步闭环并发布 v0.4.0。

**Architecture:** `self update` 复用 `releaseDriver` 的 GitHub API 访问（`SKILLS_GH_API`/`SKILLS_GH_MIRROR`）与 `sumsLookup`，下载校验后原子替换自身并 `syscall.Exec` 重跑；`sync` 前按 `self_update` 配置做带 24h 缓存的自动检查；`rollback` 复用 `tools.lock.d` 与 `cmdToolSync`；`skills` 自身用 `self` driver 的 `self_update_cmd` 加 `$VERSION` 展开实现精确版本。

**Tech Stack:** Go stdlib（net/http、crypto/sha256、syscall、encoding/json），现有 `BurntSushi/toml`，无新增依赖。

**Spec:** `docs/spec-stage4.md`（上游 `docs/spec-tools.md` / `docs/plan-tools.md`）

## Global Constraints

- 单包 `package main`，不新增第三方依赖。
- 所有写盘用「同目录 tmp + rename」；所有外部命令与 HTTP 带超时（HTTP 5 分钟，命令 10 秒/90 秒）。
- 错误与输出沿用中文风格：`fail(err)` 退出 2，`printJSON(v)` 输出 JSON，`--check` 有差异退出 1。
- 不兼容旧版行为改动外的既有输出：`sync --dry-run` golden 必须逐字节不变。
- 不提交 `_research/`、`docs/design-v2.md`。
- Windows 必须能编译（`GOOS=windows go build ./...`）；自替换在 Windows 明确报错。

## Review Focus

- `skills init` 目标文件已存在且没给 `--force`：不截断、不覆盖，退出 2；父目录不存在时自动创建。
- `self update` 资产缺失 / `checksums.txt` 缺失 / sha 不匹配 / 下载中断：原二进制字节与权限不变，退出 2。
- 目标版本 == 当前版本（含 `exec` 重跑后）：不下载、不替换、退出 0，不能死循环。
- `sync` 前自动更新遇到断网或 5xx：只打一行 stderr 警告，sync 自身结果与退出码不变；`daily` 失败后写 `checked_at` 防重试风暴。
- `rollback` 在无 git 仓库 / 文件从未提交 / 只有一个历史提交时：报错且不改锁文件。
- `self_update_cmd` 含 `$VERSION`（如 `skills self update --version $VERSION`）时展开为锁定版本，而非 shell 环境变量。
- `tools.lock.d` 不存在或只有 release 工具时，新增代码零影响、零额外网络请求。

---

### Task 1: `skills init`

**Files:**
- Create: `init.go`
- Create: `init_test.go`
- Modify: `main.go`（`run()` 增加 `case "init"`，`usageText` 加一行）

**Interfaces:**
- Produces: `func cmdInit(args []string) int`
- 目标路径复用 `defaultUserConfigPath()`（尊重 `--config` / `SKILLS_CONFIG`）。

- [ ] **Step 1: 写失败测试** `init_test.go`
  - `TestInitWritesUserConfig`：`cmdInit([]string{"--config", path, "--repo", "https://example.com/s.git", "--ref", "dev", "--dir", "~/skills", "--machine", "m1"}) == 0`；`loadConfigAt(path)` 读回 `Remote.Repo`、`Remote.Ref`、`Machine.Name`、`Install.Dir`。
  - `TestInitRefusesOverwriteWithoutForce`：先写已有内容；不带 `--force` 退出 2 且字节不变；带 `--force` 退出 0 并更新。
  - `TestInitDefaults`：只给 `--config` + `--repo` 时 `ref=main`、`machine` 非空。
- [ ] **Step 2: 跑测试确认 FAIL**（`undefined: cmdInit`）
- [ ] **Step 3: 实现 `cmdInit`**：flags `--repo/--ref/--dir/--machine/--tools-dir/--config/--force/--json`；`os.Stat` 存在且无 force 报错；渲染 TOML（`[machine]`、`[remote]`、`[install]`、`[tools]`，空字段省略）；写临时文件后 `loadConfigAt` 自检再 rename；`--json` 打印 `{path, repo, ref, machine, install_dir, tools_dir}`。
- [ ] **Step 4: 跑测试确认 PASS**（`go test ./... -run TestInit`）
- [ ] **Step 5: 提交** `feat: skills init 写入用户配置`

---

### Task 2: `skills self update`

**Files:**
- Create: `self_update.go`
- Create: `self_update_test.go`
- Create: `reexec_unix.go`（`//go:build !windows`，`func reexecSelf(exe string, args []string) error` 用 `syscall.Exec`）
- Create: `reexec_windows.go`（`//go:build windows`，返回「Windows 不支持自替换」错误）
- Modify: `self.go`（`cmdSelf` 分发 `update`）
- Modify: `config.go`（抽 `func skillsCacheDir() string`，`blobCacheDir()` 改用它）

**Interfaces:**
- Produces:
  - `type selfUpdateInfo struct { Current, Latest, Tag, Asset, URL, SHA256 string; Update bool }`
  - `func selfUpdateAssetName(goos, goarch string) string`（windows 加 `.exe`）
  - `func resolveSelfUpdate(cfg config, current, want string) (selfUpdateInfo, error)`
  - `func applySelfUpdate(target string, info selfUpdateInfo, client *http.Client) error`
  - `func selfExecutable() (string, error)`
  - `type selfUpdateRequest struct { Check, JSON, NoExec bool; Version, Config, Exe string }`
  - `func runSelfUpdate(req selfUpdateRequest) int`
  - `func cmdSelfUpdate(args []string) int`

- [ ] **Step 1: 写失败测试** `self_update_test.go`
  - `TestResolveSelfUpdateFindsAssetAndSum`：`newFakeGitHub` 放 `v0.4.0` 资产 `skills-<plat>` + `checksums.txt`（内容 `sha256  skills-<plat>`）；`resolveSelfUpdate(cfg, "0.3.0", "")` → `Latest=="0.4.0"`、`Update`、`Asset`、`SHA256` 正确；资产缺失或 sums 缺失返回错误。
  - `TestApplySelfUpdateReplacesTarget`：临时 target 写 `old` 0644；`httptest` 提供新内容；`applySelfUpdate` 后内容变新、mode 0755。
  - `TestApplySelfUpdateRejectsTampered`：资产内容与 sha 不符 → 返回错误，target 内容不变。
  - `TestRunSelfUpdateCheckExitCodes`：`current=latest` → 0；`current<latest` → 1；`--version` 指定同版本 → 0（不替换）。
  - `TestRunSelfUpdateForceVersionReplaces`：`selfUpdateRequest{Version:"0.4.0", Exe: tmpExe, Config: cfgPath, NoExec: true}` → tmpExe 被替换。
  - `TestSelfUpdateAssetName`：`skills-darwin-arm64`、`skills-windows-amd64.exe`。
- [ ] **Step 2: 跑测试确认 FAIL**
- [ ] **Step 3: 实现**
  - `resolveSelfUpdate`：`newReleaseDriver(cfg).fetchRelease("yujinping/skillctl", tag)`；tag 缺省 latest，显式版本补 `v`；找资产、取 `checksums.txt`（用 `fetchAsset`）、`sumsLookup`；`URL = gh.mirrorURL(asset.URL)`；`Update` 规则见 spec §4.2。
  - `applySelfUpdate`：`http.Get`（client 超时 5 分钟）→ 临时文件同目录写并算 sha256 → 不匹配删临时文件报错 → chmod 0755 → rename。
  - `runSelfUpdate`：`--check` 打印/JSON 并按 `Update` 返回 0/1；同版本退出 0；执行 `applySelfUpdate`；`!NoExec` 时 `reexecSelf(exe, os.Args)`。
  - `cmdSelfUpdate` 解析 `--check/--version/--config/--json`。
- [ ] **Step 4: 跑测试确认 PASS**
- [ ] **Step 5: 提交** `feat: skills self update 原子自更新`

---

### Task 3: `sync` 前自动自更新

**Files:**
- Modify: `self_update.go`（新增 `maybeAutoSelfUpdate`）
- Modify: `sync_only.go`（`cmdSync` 开头调用）
- Modify: `self_update_test.go`

**Interfaces:**
- Produces: `func maybeAutoSelfUpdate(args []string) (exe string, updated bool)`（内部读缓存、查 release、替换、写缓存；错误吞掉但返回 false）
- 缓存路径：`filepath.Join(skillsCacheDir(), "self-update.json")`，结构 `{checked_at, latest}`。

- [ ] **Step 1: 写失败测试**
  - `TestAutoSelfUpdateDailySkipsFreshCache`：写缓存 `checked_at=now`，设置不可达 API；`maybeAutoSelfUpdate` 返回 `updated=false` 且不报错。
  - `TestAutoSelfUpdateDailyAppliesAndWritesCache`：缓存过期 + fake GitHub 有新版 + 临时 exe 注入用 `SKILLS_SELF_EXE`？——不引入新 env：把替换目标抽成 `autoSelfUpdate(cfg config, exe string, now time.Time)` 便于注入 exe；`maybeAutoSelfUpdate` 只做参数收集。测试调 `autoSelfUpdate`。
  - `TestAutoSelfUpdateDisabledByEnv`：`SKILLS_NO_SELF_UPDATE=1` → no-op。
  - `TestAutoSelfUpdateAlwaysIgnoresFreshCache`。
  - `TestAutoSelfUpdateErrorThrottledDaily`：API 500 → 返回 false、写 `checked_at`、不 panic。
- [ ] **Step 2: 跑测试确认 FAIL**
- [ ] **Step 3: 实现** `maybeAutoSelfUpdate` + `autoSelfUpdate(cfg, exe, now)`；`cmdSync` 开头：`if exe, ok := maybeAutoSelfUpdate(args); ok { _ = reexecSelf(exe, os.Args) }`；`--dry-run` 与 `SKILLS_NO_SELF_UPDATE` 早退。
- [ ] **Step 4: 跑测试确认 PASS**，并确认 `go test ./...` 与 e2e golden 不变
- [ ] **Step 5: 提交** `feat: sync 前按配置自动检查自更新`

---

### Task 4: `self` driver 模板展开 + `skills` 自身登记

**Files:**
- Modify: `self_driver.go`（Apply 前 `expandTemplate`）
- Modify: `self_driver_test.go`
- Modify: `tool_adopt.go`（`skills` + `--manager self` 默认值）
- Modify: `tool_adopt_test.go`

**Interfaces:**
- `selfDriver.Apply` 把 `u.SelfUpdateCmd` 里的 `$VERSION/$OS/$ARCH/$TRIPLE` 展开后再 `sh -c`。
- `cmdToolAdopt`：`manager == "self" && cmdName == "skills"` 且未给 `--self-update-cmd` → `skills self update --version $VERSION`；未给 `--repo` → `yujinping/skillctl`。

- [ ] **Step 1: 写失败测试**
  - `TestSelfApplyExpandsVersionTemplate`：fake 更新命令 `fakeupd --version $VERSION` 记录参数，`u.Version=0.6.0` → 日志含 `--version 0.6.0`。
  - `TestAdoptSkillsDefaultsSelfUpdate`：fake `skills` 可执行文件打印 `skills 0.4.0`；`cmdToolAdopt([]string{"--root", root, "--manager", "self", "skills"})` → `Source.Repo=="yujinping/skillctl"`、`SelfUpdateCmd=="skills self update --version $VERSION"`、`Manager=="self"`、`Version=="0.4.0"`。
- [ ] **Step 2: 跑测试确认 FAIL**
- [ ] **Step 3: 实现**
- [ ] **Step 4: 跑测试确认 PASS**
- [ ] **Step 5: 提交** `feat: self driver 支持版本模板，adopt 自动登记 skills`

---

### Task 5: `skills tool rollback`

**Files:**
- Create: `tool_rollback.go`
- Create: `tool_rollback_test.go`
- Modify: `tool.go`（`case "rollback"` 调 `cmdToolRollback`）

**Interfaces:**
- Produces: `func cmdToolRollback(args []string) int`
- flags：`--root`、`--config`、`--dir`、`--to`、`--dry-run`
- 历史读取：`git log --format=%H -- tools.lock.d/<id>.json` + `git show <sha>:<path>`，`parseUnit` 校验。

- [ ] **Step 1: 写失败测试**
  - `TestToolRollbackRevertsLockAndSyncs`：临时 git 仓库两次提交 `tools.lock.d/demo.json`（1.0.0 → 2.0.0）；fake GitHub 两个 release；`cmdToolRollback([]string{"--root", root, "--dir", bin, "demo"}) == 0` → 锁回到 1.0.0、`bin/demo` 内容为 1.0.0、stdout 含回滚提示。
  - `TestToolRollbackToVersion`：三版 1.0.0/2.0.0/3.0.0，`--to 1.0.0` → 回到 1.0.0。
  - `TestToolRollbackNoHistory`：只有一次提交 → 非 0，锁文件不变。
  - `TestToolRollbackDryRunNoWrite`：`--dry-run` 不改锁、不装二进制。
- [ ] **Step 2: 跑测试确认 FAIL**
- [ ] **Step 3: 实现**
  - 找 root；读当前 `tools.lock.d/<id>.json`；`runGit(root, "log", "--format=%H", "--", rel)`；用 `git show HEAD:<rel>` 得基线版本；按 `--to` 或「第一个不同 Version」选提交；`parseUnit`；`--dry-run` 只打印；`saveUnit` 写回；调 `cmdToolSync` 转发 `--root/--config/--dir`。
- [ ] **Step 4: 跑测试确认 PASS**
- [ ] **Step 5: 提交** `feat: tool rollback 沿历史回退锁并同步`

---

### Task 6: 文档、版本号与全量验证

**Files:**
- Modify: `main.go`（`version = "0.4.0"`、usageText 补 init/self/tool rollback 说明）
- Modify: `README.md`（新增「工具同步」一节，含 tools.lock.d/skills.json 示例）
- Modify: `docs/usage.md`（init、tool 子命令、self update、配置 [tools]）
- Modify: `docs/spec-tools.md`（状态改已实现，补 npm/self/rollback/init 裁决）
- Modify: `docs/plan-tools.md`（阶段状态与阶段 4 指向 `docs/plan-stage4.md`）
- Modify: `.superpowers/sdd/plan-tools/progress.md`（ledger）

- [ ] **Step 1: 更新文档与版本号**
- [ ] **Step 2: 全量验证**：`gofmt -l .`、`go vet ./...`、`go test ./...`、`./e2e.sh`、`GOOS=windows GOARCH=amd64 go build ./...`
- [ ] **Step 3: 手工验收（沙箱）**
  - 本地 HTTP 假源跑 `skills self update --check` 与 `--version` 真替换；
  - `tool rollback` 临时仓库验证；
  - `skills init` + `skills sync` 临时 HOME 验证消费端三步流程。
- [ ] **Step 4: 提交** `docs: tools 同步闭环文档与 v0.4.0`
- [ ] **Step 5: 询问是否 push 与打 `v0.4.0` tag**（共享分支推送前确认）
