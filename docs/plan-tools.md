# plan：tools 同步实施计划

> 历史文档：v0.4.0 及之前的命令名为 `skills`、仓库名 `skillctl`。

状态：阶段 0–4 已完成。阶段 4 的细化任务见 `docs/plan-stage4.md`。

对应 `docs/spec-tools.md`。基线 `v0.3.0`（单包 `package main`，约 3.2k 行，无新增第三方依赖，测试用 stdlib `httptest`）。

原则：**每个阶段独立可发布、行为可回归**。阶段 0 是纯重构，功能零变化；阶段 1 起才引入新行为。

---

## 阶段 0：抽出 driver 与 Unit（行为不变）

目标：把 sync 里"技能专属"的部分挪进 driver，核心只剩计划/应用/记账，为 tools 让路。

**改动**

- 新增 `unit.go`：`Unit`、`Artifact`、`InstallSpec`、`Source` 结构；`loadToolsDir(root)`、`saveUnit(root, u)`（原子写）、
  `validateUnit(u)`（id/manager/version/sha256/平台键校验）。
- 新增 `driver.go`：`Probe`、`Plan`、`ApplyOpts`、`Driver` 接口 + `drivers map[string]Driver` 注册表（本阶段只注册 `skill`）。
- 新增 `skill_driver.go`：把现有 `sync.go` 中的 `verifyTree`、`ensureRealInstallDir`、registry 物化/软链切换
  包成 `skillDriver`；`sync.go` 改为遍历 `Driver`。
- `app.go` 的 `dest(name)` 保留（skill driver 用），新增 `destFor(kind,name)` 或在 driver 内自算。
- `main.go` 只加 `tool` / `self` 子命令的空壳（返回「未实现」，不改变现有命令行为）。

**验收**

- `go test ./...`、`e2e.sh`、`gofmt -l`、`go vet` 全绿。
- `skills sync --dry-run` 的输出与改动前逐字节一致（e2e 里加 golden 断言）。
- `skills.lock.d/` 无任何格式变化。

---

## 阶段 1：`tools.lock.d/` 锁 + `release` driver + `tool sync/status`

目标：能按锁把工具装到精确版本（可升可降），只支持 GitHub Release。

**改动**

- `unit.go`：`tools.lock.d/` 目录读写；`artifacts[platform]` 懒填充（缺键时由 Resolve 生成，`sync` 只读不写）。
- 新增 `platform.go`：`runtime.GOOS/GOARCH` → `darwin-amd64` 等键；模板变量 `$VERSION/$OS/$ARCH/$TRIPLE`。
- 新增 `release_driver.go`：
  - `Resolve`：`GET {api}/repos/<repo>/releases/latest`（或 tag）→ 选资产（模板）→ 读 `sums` → 取 sha256。
  - `Apply`：下载到 `$SKILLS_CACHE/blobs/<sha256>`（命中即复用）→ 校验 → tmp 文件 + rename 原子替换 →
    备份 `<cmd>.bak-<旧版本>` → 失败 `mv` 回滚。
  - 支持 `.tar.gz` / `.zip` / 裸二进制三种资产（借鉴 upgrade-cli 的 `P_ASSET_TYPE`）。
- 新增 `tool_sync.go`：`cmdToolSync`；`cmdSync` 增加 `--only all|skills|tools`，默认 `all`。
- 新增 `tool_status.go`：读锁 + `Probe`，输出表格/`--json`；drift 退出 1。
- 安装目录新增 `.tools-manifest.json`（与 `.skills-manifest.json` 同款）：记录本机装过的工具，供 `--prune` 安全删除（默认不删）。
- 测试：`httptest` 假 GitHub（release JSON + 资产 + sums），覆盖 正常安装/降级/校验失败/资产缺失/缓存命中。

**验收（沙箱，不碰真机）**

- 用 md2x（裸二进制）、rust-anything（tar.gz + triple）、cdx（裸二进制）三条真实 release 配置，
  在 `--dir /tmp/...` 下从 2 个不同旧版本收敛到锁版本；篡改资产必须失败且原文件不变。
- `sync --only skills` 与 v0.3.0 行为一致（回归）。
- 离线（断网 + 缓存已命中）可完成安装。

---

## 阶段 2：`tool upgrade` + 自动登记/推送

目标：升级后自动写锁、commit、push；失败可排队。

**改动**

- 新增 `tool_upgrade.go`：`Resolve(latest)` → `Plan`（只升不降）→ `Apply` → `Verify` → 写 `tools.lock.d/<id>.json`
  → `git pull --rebase --autostash` → commit → push。`--no-push` 只提交。
- `gitops.go` 扩展：`commitPaths(dir, paths, msg)`、`pullRebase`、`push`（复用 `gitCommitAll` 的内部逻辑，
  但只 stage 目标文件，避免把用户工作区其它改动带进提交）。
- 新增 `pending.go`：`.skillctl/pending/<id>.json`（仓库外的本地状态）；`sync`/`status` 开始时尝试 flush；
  push 成功即删。
- 冲突策略：同一工具 rebase 冲突 → 读双方 JSON，按「版本高者胜 + artifacts 并集」重写后 `git add` 继续；
  其他文件冲突则中止，提示人工处理。
- 测试：两个临时 clone + `git init --bare` 做 origin 的 e2e：A upgrade → push → B sync →
  `--version` 相同；模拟 push 失败 → pending 生成 → 恢复后 flush 成功。

**验收**

- 真机（`~/.local/bin`）升一个自有工具并 push，另一台/另一 clone `sync` 得到相同版本。
- `--dry-run` 零写入；push 被拒时退出码非 0 且 pending 可重放。

---

## 阶段 3：`adopt` + npm/brew/self driver

目标：新工具零代码接入；托管型工具给正确指引。

**改动**

- 新增 `tool_adopt.go`：`command -v` → 真实路径 → 归类（`lib/node_modules`→npm，`Cellar`/`/opt/homebrew`→brew，
  其他按 `--version` 输出里的 URL 猜 repo）→ 读版本 → 生成 JSON；`--check` 只打印。
- 新增 `npm_driver.go`：`npm view` 解析 + `npm i -g pkg@ver`；`Probe` 用 `npm ls -g --json`。
- 新增 `brew_driver.go`：只 `Probe`/`Plan`，`Apply` 返回 `blocked` 与 `brew upgrade <formula>`。
- 新增 `self_driver.go`：`Probe` + 调注册在 unit 里的更新命令（需在 unit 增 `self_update_cmd`，或按 manager 约定）。
- 测试：用 fake `npm`/`brew` 脚本（PATH 注入）覆盖解析、blocked、apply 调用参数。

**验收**

- 本机 `ocr`（npm 全局）→ `adopt` 生成 `tools.lock.d/ocr.json`，`status` 显示 managed 与落后版本，`sync` 不动文件。
- `md2x`/`cdx`/`rust-anything` 三个 `adopt --check` 输出与手写 JSON 等价。

---

## 阶段 4：自更新、rollback、文档与发布

**改动**

- 新增 `self_update.go`：GitHub release 取 `skills-<os>-<arch>` → sha256 → 原子替换自身 → `exec` 重跑；
  `self_update=daily` 在 `sync` 前检查（24h 缓存，`SKILLS_NO_SELF_UPDATE=1` 关闭）。
- 新增 `tool_rollback.go`：取该文件上一版提交 → 写回 → `sync --only tools`。
- `tools.lock.d/skills.json` 登记自身，形成闭环。
- 文档：README 增「工具同步」一节；`docs/usage.md` 加命令说明；`docs/spec-tools.md` 状态改「已实现」。
- 发布 `v0.4.0`；CI 加 `gofmt -l`、`go vet`、`e2e.sh`。

**验收**

- `skills self update --check` 与真实更新（可先指向本地 `file://` 假源）通过。
- `tool rollback` 把某工具退回上一锁版本并完成 sync。
- 新机器：`install.sh` → `skills init --repo …` → `skills sync` 三步得到与作者机一致的技能集与工具版本。

---

## 横向约束与实现注意

- **不加第三方依赖**（除已有 `BurntSushi/toml`）；HTTP、JSON、sha256、zip/tar 全用 stdlib。
- 所有写盘用「tmp + rename」；所有命令执行带超时（参考 upgrade-cli 的 90s 验证窗口）。
- 一切删除遵守现有纪律：只删 manifest 记录过的；`--prune` 显式开启。
- 日志与错误沿用现有风格：`fail(err)`、`printJSON`、中文提示；退出码 0/1/2 与 v0.3.0 语义一致。
- `docs/design-v2.md` 是未入库草案，**不提交、不合并**；本计划与它互不依赖。
- 每个阶段一个 PR/提交序列；阶段 0 必须单独可回滚（纯重构）。

## 预估

| 阶段 | 内容 | 估时 |
| --- | --- | --- |
| 0 | driver 抽取 + 回归 | 2–3 天 |
| 1 | tools 锁 + release driver + sync/status | 3–5 天 |
| 2 | upgrade + push + pending + e2e | 2–3 天 |
| 3 | adopt + npm/brew/self | 2–3 天 |
| 4 | 自更新 + rollback + 文档 + 发布 | 2–3 天 |

## 完成定义（DoD）

1. `docs/spec-tools.md` §10 的 7 条验收全部有自动化或可复现的手工步骤。
2. `go test ./...`、`e2e.sh`、`gofmt -l`、`go vet` 全绿。
3. 至少三个真实工具（md2x/cdx/rust-anything）完成「A 机升级 → push → B 机 sync」闭环。
4. 旧仓库（无 `tools.lock.d/`）行为零变化。
