# spec：tools —— 把 CLI 版本也纳入 lock + sync

状态：已实现（阶段 0–4）· 2026-12-15 · 基线 `v0.3.0` · 关联 `docs/plan-tools.md` / `docs/spec-stage4.md`

> 更新：仓库定位、配置归属、发布流程和同工具冲突规则已由 `docs/spec-repository.md` 取代，本文其余部分仍描述工具 driver 与 lock 契约。

## 1. 目标与非目标

**目标**

1. 一台机器升级 CLI 后写入仓库并 push；其他机器一条 `ces sync` 收敛到**同一版本**（允许降级）。
2. 一个工具一个 JSON 文件，多机并发改不同工具时 git 不冲突。
3. 新增一个工具（实例）**不写代码**；新增一种来源/管理器只加一个 driver。
4. 单二进制、一次配置、自更新；新机器 `install.sh` + `ces init` + `ces sync` 三步到位。
5. 技能同步行为不变：`skills.lock.d/<name>.json`（一技能一文件）仍是技能的唯一清单，`config.toml` 仍是"装到哪、怎么启用"。

**非目标（本版明确不做）**

- 不接管 dotfiles / launchd / 系统配置。未来若做，作为新 `kind` 的 driver 加，不改核心。
- 不替代 brew / npm：托管型工具只记录版本、报告 drift，不手改安装目录。
- 不改 skill 的 lock 语义（`skills.lock.d/` 一技能一文件已经就位；`docs/design-v2.md` 那份未入库草案与本 spec 正交，**不要顺手合并**）。

## 2. Unit 信封

一切被同步的对象都归一成 `Unit`。工具写在 `tools.lock.d/<id>.json`（一工具一文件，键名与 `id` 一致；仓库里的 `tools/` 留给用户自己放东西）。

```json
{
  "kind": "tool",
  "id": "rust-anything",
  "manager": "release",
  "source": {
    "repo": "erkamyaman/rust-anything",
    "tag": "v$VERSION",
    "asset": "rust-anything-v$VERSION-$TRIPLE.tar.gz",
    "sums": "SHA256SUMS"
  },
  "version": "6.1.0",
  "artifacts": {
    "darwin-amd64": { "name": "rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz", "sha256": "6a8e…a907" }
  },
  "install": { "cmd": "rust-anything", "dir": "~/.local/bin" },
  "verify": "rust-anything --version",
  "machines": ["*"],
  "updated_by": "mac-mini",
  "updated_at": "2026-12-15T14:00:00Z"
}
```

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `kind` | 是 | 现在只有 `tool`；未来 `files`、`service` 等 |
| `id` | 是 | 与文件名一致，`[a-z0-9][a-z0-9-]*` |
| `manager` | 是 | `release` / `npm` / `brew` / `self`，决定用哪个 driver |
| `source` | 是 | 解析器需要的定位信息；`release` 用 repo+tag/asset/sums 模板（`sums` 可省略，改用 GitHub API asset digest） |
| `version` | 是 | **期望版本，全局唯一**（不做按机器的版本分叉） |
| `artifacts` | 否 | 按平台键 `os-arch`（`darwin-amd64`、`linux-arm64`）存产物名与 sha256 |
| `install` | 是 | 命令名与安装目录（`dir` 省略时用 `[tools].dir`） |
| `verify` | 否 | 安装后的健康检查；缺省 `"<cmd> --version"` |
| `machines` | 否 | 机器名通配，缺省 `["*"]`；不匹配的机器 `sync` 跳过并标 `skipped` |
| `updated_by` / `updated_at` | 否 | 谁在哪台机器改的，`status` 用 |

**平台键与懒填充**：`upgrade` 只写当前平台的 `artifacts` 条目；别的平台 `sync` 发现缺自己的键时，
按 `source` 重新解析该版本、用上游 `sums` 校验后补写该条目并 push。跨平台一致性不靠"所有产物一次录全"。

## 3. Driver 接口

核心只做一件事：`desired vs actual → plan → apply → verify → 记账`。所有差异进 driver。

```go
type Probe struct {          // 本机现状
    Installed bool
    Version   string
    Path      string         // 真实路径（解析软链后）
    Manager   string         // 实际是谁在管：release/npm/brew/self/unknown
    Owner     string
    Writable  bool
}

type Plan struct {           // 计划
    Action string            // install | upgrade | downgrade | skip | blocked
    From, To string
    Reason string            // blocked 时给人看的原因与建议命令
}

type Driver interface {
    Probe(u Unit) (Probe, error)                  // 只读，不下载
    Resolve(u Unit, want string) (Unit, error)    // 补全 version + 当前平台 artifact
    Plan(u Unit, p Probe) (Plan, error)
    Apply(u Unit, pl Plan, opt ApplyOpts) error   // 下载/校验/安装/切换/失败回滚
    Verify(u Unit) error                          // 版本 + 健康检查
}
```

driver 注册表按 `manager` 取；`kind` 决定走哪张表。`ApplyOpts` 至少含 `DryRun`、`Backup bool`、`Force bool`。

**内置 manager**

| manager | 解析 | 安装 | 精确版本 |
| --- | --- | --- | --- |
| `release` | `github.com/<repo>/releases/latest` 跳转取 tag（指定版本走 tag 模板）；`asset`/`sums` 模板展开 `$VERSION`/`$OS`/`$ARCH`/`$TRIPLE`；`sums` 为空时用 API asset digest | 下载 → sha256 校验 → 原子替换（备份 `<cmd>.bak-<老版本>`） | 是 |
| `npm` | `npm view <pkg> dist-tags.latest` / 指定版本 | `npm i -g <pkg>@<version>` | 是 |
| `brew` | `brew info --json` | **不替换**；`upgrade` 提示 `brew upgrade`，`sync` 记 drift | 否（标 `blocked: managed`） |
| `self` | 约定仓库 tag | 调 `self_update_cmd` 官方更新命令（支持 `$VERSION` 模板） | 视工具 |

**防误伤（沿用 upgrade-cli 规则，必须在 `Apply` 前判定）**：真实路径在 `Cellar/`、`/opt/homebrew`、
`node_modules/` 下，或属主不是当前用户、目录不可写 → `Plan.Action=blocked` 并给出替代命令；不自动 sudo。

## 4. 命令

```bash
ces init [--repo URL]                 # 写 ~/.config/ces/config.toml（[repository] + 机器名）
ces tool adopt <cmd> [--repo R] [--manager M] [--check]
ces tool upgrade [id...] [--version V] [--no-push] [--dry-run]
ces tool sync [id...] [--dry-run] [--prune]
ces tool status [--json]
ces tool rollback <id> [--to V]
ces sync [--only all|skills|tools]    # 默认 all；tools.lock.d/ 不存在时等价于 skills
ces self update [--check]
```

`adopt`：`command -v` → 解析真实路径 → 归类 manager → 读 `--version` → 生成 `tools.lock.d/<id>.json`；未给 `--repo` 时从 `--version` 输出或二进制中的 GitHub 地址推断仓库，tag 支持带前缀的 semver（如 `rust-v1.2.3`）。`release` 工具命令不在 `[tools].dir` 时记录实际安装目录；推不出 repo 才让用户补 `--repo`。`--check` 只打印将生成的 JSON。

## 5. 语义（必须实现成这样）

**upgrade**：只升不降。`Resolve` 最新 → `Plan`；已是目标版本直接退出 0。成功安装并校验后，通过 `[repository]`
的托管裸仓库更新单个 `tools.lock.d/<id>.json` 并 push（`chore(tools): bump <id> <from> -> <to>`），不需要本地 clone。
push 失败**不丢状态**：本机安装保持，待发布记录写入本机状态目录（`CES_STATE`，默认 `~/.local/state/ces/pending`），
退出码非 0 并提示下次可推送命令重试。`--no-push` 只保存本机待发布记录。
完整流程见 `docs/spec-repository.md` 第 5–6 节。

**sync**：目标是"磁盘 = lock"，**允许降级**（与 upgrade 的分界线）。逐工具 `Probe` → 版本相同跳过；
不同则 `Apply` 到 `version` 指定值；`Verify` 失败自动回滚并报错。并发沿用 `resolveJobs`（≤9），
下载按 sha256 存 `$CES_CACHE/blobs/<sha256>` 复用。默认**不卸载** lock 之外的已装工具，`--prune` 才删
（且只删 manifest 记录的、由本工具装过的）。

**status**：表格 期望/实际/manager/动作；有 drift 退出 1，全一致 0；`--json` 供脚本消费。

**rollback**：从 `[repository]` 的托管仓库历史里读取 `tools.lock.d/<id>.json` 的上一版（或 `--to V` 指定的历史版本），
安装并校验该版本后，复用与 upgrade 相同的单文件发布流程；不做复杂历史遍历，也不需要本地 clone。

**skills 部分完全不变**：`sync` 的 skills 分支、manifest、prune 语义、`update/add` 都不动；只加 `--only`。

## 6. 提交、并发与冲突

- 一工具一文件 → 两台机器升不同工具时 rebase 天然无冲突。
- 同一工具两台机器同时升级 → 远端锁文件在基础 commit 后被改过时停止并报告冲突；不自动选“更高版本”，
  不做语义合并、不覆盖、不 force push。冲突副本保留在缓存 worktree 并给出路径，由人决定保留哪个版本。
- 锁文件校验：`version` 必须 semver；`sha256` 必须 64 位 hex；`artifacts` 键必须 `os-arch`；不合法 fail-closed。
- 可选：提交签名（SSH），`status` 展示 `updated_by`，不强制。

## 7. 配置与环境变量

用户配置 `~/.config/ces/config.toml` 保存本机设置：`[repository]`、`[workspace]`、`[machine]`、`[install]`、`[tools]`；
仓库里的 `config/skills/config.toml` 只保存集合共享配置（如 `[registry]`）。`tool` 命令的 repository 可用
`--repository/--ref` 临时覆盖，`--config` 只选择用户配置文件。旧字段与兼容后备规则见 `docs/spec-repository.md` 第 8 节。

以下字段写入用户配置 `~/.config/ces/config.toml`，不再写入仓库：

```toml
[machine]
name = "mac-mini"           # tools 的 machines 过滤 / updated_by

[tools]
dir = "~/.local/bin"        # 工具默认安装目录
autopush = true             # upgrade 后自动 commit+push
github_api = "https://api.github.com"
mirror = ""                 # 可选：https://gh.catmak.name/https://github.com
self_update = "daily"       # off | daily | always：sync 前自动检查 ces 自身
```

`[workspace].root` 只服务 `add`、`update` 和显式 `sync --root`，不影响 `tool` 命令或默认 `sync`；
`[tools].self_update` 控制 `sync` 前自动检查，`[tools].github_api` / `mirror` 供 `ces self update` 使用，
`[machine].name` 写入锁的 `updated_by`。旧配置 `[remote]`、顶层 `root` 和仓库本机字段在一个兼容周期内仍可读取并告警。

环境变量（优先级更高，测试用）：`CES_GH_API`、`CES_GH_MIRROR`、`CES_NO_SELF_UPDATE`、`CES_CACHE`、`CES_STATE`。

## 8. 自更新

`ces self update`：读 `yujinping/ces` 最新 release → 下载 `ces-<os>-<arch>` → 用 `checksums.txt`
校验 sha256 → 原子替换自身 → `exec` 新进程重跑原命令；`--check` 只查不下载（有更新退出 1），`--version V` 锁定版本（也支持降级）。
`self_update=daily|always` 时 `sync` 顺带检查（`daily` 24h 缓存，`CES_NO_SELF_UPDATE=1` 关闭，`--dry-run` 不触发），失败只告警不阻断。
`ces` 自己也登记在 `tools.lock.d/ces.json`（`ces tool adopt --manager self ces` 生成），与其他工具同一套账。

## 9. 兼容与发布

- 无 `tools.lock.d/` 目录的仓库行为与 v0.3.0 完全一致（回归测试必须覆盖）。
- `ces sync` 默认 `--only all`：有 `tools.lock.d/` 才装工具，没有就短路等价于 skills。
- 发布 `v0.4.0`；`install.sh` 与 release 流水线不变。

## 10. 验收标准

1. 同一仓库两份 clone：A `tool upgrade rust-anything` → push；B `tool sync` 后 `--version` 与 A 一致。
2. 把 A 的版本调回旧值并 push → B `sync` **降级**成功且有备份/回滚路径。
3. 篡改下载内容 → sha256 失败，安装不发生，原二进制不变。
4. brew/npm 托管的工具 → `status` 标 `blocked/managed`，给出正确命令，`sync` 不动文件。
5. 两台机器升不同工具 → 两次 push 无冲突；同一工具 → 一个成功、另一个报告冲突且不覆盖。
6. `--check`/`--dry-run` 全程零写入；离线时 `sync` 用缓存可装已锁定版本。
7. `go test ./...`、`e2e.sh`、`gofmt`、`go vet` 全绿。
