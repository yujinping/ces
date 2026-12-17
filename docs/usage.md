# 使用说明

技能侧有三条功能命令，另有 `init`、`tool`、`self` 负责新机器接入与 CLI 工具同步：

| 命令 | 只做什么 | 不做什么 |
| --- | --- | --- |
| `add` | 登记技能到 `skills.lock.d/<name>.json`；`--vendor` 才写仓库副本 | 不碰安装目录 |
| `update` | 刷新 lock（registry pin、builtin hash、vendor 副本） | 不碰安装目录 |
| `sync` | 按 lock 部署到安装目录，强制覆盖 | 不更新 lock、不提交 |

技能侧 lock 的 commit / push / rebase 由作者在 workspace 里完成；工具锁由 tool 发布流程更新。

## lock

`skills.lock.d/` 是唯一清单，**一技能一文件**，随仓库入库：

```
skills.lock.d/
├── handoff.json
└── my-skill.json
```

`skills.lock.d/handoff.json`：

```json
{
  "kind": "skill",
  "name": "handoff",
  "source": "registry",
  "repo": "https://github.com/yujinping/handoff.git",
  "ref": "main",
  "commit": "5c0fa1cc5207b0aa249a320bb227a764b500688c",
  "path": "skills/handoff",
  "tree_hash": "e15e...30c4"
}
```

`skills.lock.d/my-skill.json`：

```json
{
  "kind": "skill",
  "name": "my-skill",
  "source": "builtin",
  "path": "skills/my-skill",
  "tree_hash": "9a2b...77c1"
}
```

- 文件名必须与 `name` 一致；`kind` 固定 `skill`，不合法 fail-closed。
- `source`：`registry` / `builtin` / 省略或 `vendor`。
- `registry`、`vendor`：必须有 `repo`、`ref`、40 位 `commit`。
- `builtin`：不能有 `repo/ref/commit`；内容就是聚合仓库的 `skills/<name>`。
- `tree_hash`：内容摘要（相对路径 + 可执行位 + 文件 SHA-256，排序遍历），
  用于 `sync` 校验 lock 与内容一致。
- `builtin` 不 pin commit：版本跟聚合仓库的 ref 走。要冻结整体版本，给仓库打 tag。
- 新增/删除技能就是新增/删除文件：两台机器各加一个技能不会冲突。

## init

```bash
ces init --repo https://github.com/you/agents-skills.git
ces init --repo ... --ref main --dir ~/.agents/skills --machine mac-mini
ces init --root ~/workspace/agents-skills   # 设置仅本地编辑使用的 workspace
ces init --repo ... --force   # 覆盖已有 ~/.config/ces/config.toml
```

- 写 `--config` > `CES_CONFIG` > `~/.config/ces/config.toml`；文件已存在且没 `--force` 时退出 2。
- `--repo/--ref` 写入 `[repository]`，`--root` 写入 `[workspace].root`；机器名、安装目录等本机字段也写入用户配置。
- `init --root` 不 clone 仓库，也不把 workspace 当成工具发布目标。
- 新机器三步：`install.sh` → `ces init --repo ...` → `ces sync`。

## add

```bash
# 从集合站索引解析（默认 registry，不存仓库副本）
ces add handoff

# 临时指定索引地址
ces add handoff --registry https://example.com/skills.json

# 手工指定上游；默认 registry，--vendor 才在仓库保存副本
ces add handoff --source https://github.com/yujinping/handoff.git --ref main
ces add handoff --source ... --ref main --vendor

# 上游目录不在 skills/<name>
ces add handoff --source ... --path path/to/skill

# 只登记已有目录（隐含 --vendor）
ces add handoff --source ... --existing

# 重新登记 / 改 ref
ces add handoff --source ... --ref v0.2.5 --force
```

- 省略 `--source` 时读 workspace 里的仓库配置 `[registry].index`，默认 `ref=main`、`path=skills/<name>`。
- 会校验上游 `SKILL.md` 的 frontmatter（`name` 一致、`description` 非空且 ≤1024 字符）。
- `add` 只修改本地 workspace，不安装、不 commit、不 push；安装由 `ces sync` 负责。旧 `--repo` 仍可用并提示迁移。
- 自建技能不用 `add`：直接建 `skills/<name>/SKILL.md`，`ces update` 会自动登记成 `builtin`。
- vendor 转 registry 用 `ces update --migrate`，不要用 `add --force` 切来源。

## update

```bash
ces update                  # 刷新 lock 与 vendor 副本
ces update --dry-run        # 只看计划
ces update --check          # 有变化退出 1，不写文件（CI 用）
ces update --merge          # vendor 本地有改动时三方合并
ces update --to v0.2.5      # 本次更新到指定 ref / tag / commit
ces update --migrate        # vendor -> registry，删除仓库副本（需确认）
ces update --migrate --yes  # 非交互环境
```

顺序：

1. **重建 builtin**：扫描 `skills/`，只登记含有效 `SKILL.md` 的目录
   - 新目录 → 加 `source: "builtin"` + `tree_hash`；
   - 已有 builtin 且内容变化 → 刷新 `tree_hash`；
   - 空目录、缺 `SKILL.md`、frontmatter 不合法 → 不登记；原本登记过的条目一并移除；
   - 目录被删除 → 移除条目；
   - 已有 vendor 条目的目录不动。
2. **migrate**（可选）：vendor 条目改为 registry，删除仓库副本；安装目录由 `sync` 重建。
3. **刷新 registry / vendor**：
   - registry：解析上游新 commit，只更新 lock，不安装；
   - vendor：更新仓库副本；本地有改动默认拒绝，`--merge` 三方合并。

`update` 不保存安装目录的任何东西。`--check` / `--dry-run` 都不写文件；
`--check` 有变化退出 1，`--dry-run` 退出 0。registry / vendor 的刷新用工作池并发，
`--jobs N` 指定并发数（默认按 CPU 数自动，范围 1~9）。

## sync

```bash
ces sync                                      # 默认使用用户配置的 [repository]
ces sync --repository https://... --ref main  # 临时覆盖集合仓库，不改变 workspace
ces sync --only tools                         # 与 ces tool sync 相同
ces sync --root ~/workspace/agents-skills     # 显式使用本地 workspace 收敛
ces sync --dir /tmp/skills --dry-run
```

- **默认 repository 模式**：从 `[repository].repo/ref` 读取同一个 commit 的 `skills.lock.d/`、`tools.lock.d/` 和仓库配置。`[workspace].root` 和当前目录不参与选择。
- **显式 workspace 模式**：只有命令行给出 `--root DIR` 才读取该 checkout。`--only all` 时技能和工具都读这一份 workspace；此模式不写仓库。
- `--from` 仍是 `--repository` 的兼容别名，会提示弃用；它不会进入 workspace 模式。
- `builtin/vendor` 从选定快照复制，`registry` 从官方仓库按 pin 拉取。
- **强制部署**：目标已存在就替换；目标或安装根是软链时，先删除软链，再写真实目录。
- **默认清理**：只删“上次 `sync` 装过、本次 lock 已没有”的技能；托管集合记在安装目录的 `.skills-manifest.json`，`--no-prune` 关闭清理。
- 工具存在未解决待发布记录时，`sync` 不降级该工具，其余继续收敛，整条命令最终返回非零。
- `--json` 可与 `--only skills` 或 `--only tools` 使用；默认 `--only all` 若同时包含技能和工具会拒绝混用 JSON，只有技能时仍可输出 JSON。
- `sync` 不修改 lock，也不提交；技能作者仍在 workspace 执行 `update`、git commit/push。

## tool（CLI 工具锁）

`tools.lock.d/<id>.json` 一工具一文件，支持四种 manager：

| manager | 说明 |
| --- | --- |
| `release` | GitHub release；`source` 用 `repo` + `tag`/`asset`/`sums` 模板（`$VERSION/$OS/$ARCH/$TRIPLE`） |
| `npm` | 全局 npm 包；用 `npm ls -g --json` 探测、`npm view` 解析、`npm i -g <pkg>@<ver>` 安装 |
| `brew` | 只记录与报告 drift；需要变更时标 `blocked` 并提示 `brew install/upgrade <formula>` |
| `self` | 调 `self_update_cmd`（如 `uv self update`）；支持 `$VERSION` 展开，可精确锁定版本 |

```bash
ces tool adopt <cmd> [--repo R] [--manager M] [--check] [--json]
ces tool status [--repository URL] [--ref REF] [--json]
ces tool sync [--dry-run] [--prune]          # 等价 ces sync --only tools
ces tool upgrade [id...] [--version V] [--no-push] [--dry-run] [--jobs N]
ces tool rollback <id> [--to V] [--dry-run]
ces sync --root DIR --only tools             # 显式按 workspace 清单本地收敛
```

- `adopt/status/sync/upgrade/rollback` 使用 `[repository]`（可用 `--repository/--ref` 覆盖），不接受 `--root`，也不猜当前目录。
- `adopt`：`command -v` → 解析真实路径 → 分类并生成 Unit → 发布单工具锁。`--check` 只打印 JSON，不写状态、不发布；旧 `--repo` 在这里表示工具上游仓库，是正常参数。
- `tool upgrade` 不需要本地 clone：内部缓存自动 clone/fetch 裸仓库，在干净临时 worktree 中只改一个锁文件，再 commit、push。已安装且不低于目标版本时不会降级。
- `tool upgrade` 安装前把目标 Unit、原版本、repository/ref 和基础 commit 写入本机持久记录。push 因网络、认证、分支保护或 `--no-push` 未完成时，本机已验证版本保留，命令明确报告尚未发布；下一次 upgrade/adopt/rollback 或 sync 会先重试。
- 远端只改了其他工具的锁时会基于最新分支提交；同一工具的锁文件在基础 commit 后被其他机器改动时报告冲突，不自动语义合并、不覆盖、不 force push。冲突副本保留在 `CES_CACHE/worktrees` 并给出路径。
- `tool rollback` 从 repository 历史选择上一版或 `--to V`，沿用本机持久记录、安装校验和发布规则；`--dry-run` 不安装、不发布。
- `tool status` 对比 repository 与本机，并区分 `upgrade/downgrade`、`ahead`（本机领先但无记录）、`pending`（已有待发布记录）和 `conflict`；有 drift 或冲突退出 1。
- `tool sync` 把本机收敛到 repository 锁，允许升级和降级，但先处理或阻止待发布工具。显式本地收敛请用 `ces sync --root DIR --only tools`。
- `release` 可在锁中懒补 `artifacts[platform]`；`.tools-manifest.json` 只记录由本工具安装的 release 工具。
- 待发布记录默认位于 `~/.local/state/ces/pending`（`CES_STATE` 可覆盖），不依赖本地 checkout 或临时 worktree。

## self update

```bash
ces self update --check         # 有更新退出 1，已最新退出 0
ces self update                 # 下载、校验、原子替换、exec 重跑
ces self update --version 0.4.0 # 锁定版本（也支持降级）
```

- 来源固定 `yujinping/ces` release：资产 `ces-<os>-<arch>`，校验和取 `checksums.txt`。
- sha256 不匹配或下载失败时原二进制不变、退出 2。
- `[tools].self_update = off|daily|always`（本机用户配置；仓库旧字段仅作兼容后备）：`sync` 前自动检查；`daily` 用 24h 缓存
  （`$CES_CACHE/self-update.json` 或 `~/.cache/ces/self-update.json`），失败只告警不阻断；
  `CES_NO_SELF_UPDATE=1` 关闭自动检查，`--dry-run` 不触发。

## 配置

配置按归属拆开，不能互相兜底：

- **用户配置** `~/.config/ces/config.toml`（默认路径；`--config` > `CES_CONFIG`）：保存 `[repository]`、`[workspace]`、机器名、安装目录、GitHub API、镜像和 `autopush` 等本机选择。
- **集合仓库配置** `<repo>/config/skills/config.toml`：保存集合共用的行为，例如 `[registry].index`；sync 和工具命令从 repository 的 commit 快照读取它。
- 样例：[examples/config.toml](../examples/config.toml)。

用户配置示例：

```toml
[repository]
repo = "https://github.com/you/agents-skills.git"
ref = "main"

[workspace]
root = "~/workspace/agents-skills" # 仅本地编辑命令和显式 sync --root 使用

[machine]
name = "mac-mini"

[install]
dir = "~/.agents/skills"

[tools]
dir = "~/.local/bin"
autopush = true
github_api = "https://api.github.com"
mirror = ""
self_update = "daily"
```

仓库配置示例：

```toml
[registry]
index = "https://example.com/skills.json"
```

旧用户字段 `[remote].repo/ref`、顶层 `root` 仍会读取并提示迁移；新字段存在时优先。仓库配置里遗留的 `[install].dir`、`[machine].name` 和 `[tools]` 本机字段只在用户配置未写对应键时作为后备，输出会指出来源文件。

| 配置 | 覆盖参数 |
| --- | --- |
| `repository.repo` | `--repository`（`sync --from` 旧别名） |
| `repository.ref` | `--ref` |
| `workspace.root` | `add/update` 和显式 `sync --root` 的 `--root` |
| `install.dir` | `sync --dir` |
| `tools.dir` | `tool sync/upgrade/status --dir` |
| `registry.index`（仓库） | `add --registry` |

`workspace.root` 只用于本地编辑：解析顺序是 `--root` > `[workspace].root` > 从当前目录向上查找。配置了 workspace 不影响默认 `sync`、`tool upgrade` 或 `tool sync` 使用的 repository。

## 缓存与状态

- 上游 mirror：`CES_CACHE/mirrors`，用于 registry/builtin 导出和技能同步。
- 集合仓库缓存：`CES_CACHE/repositories/<id>.git` 与临时 worktree `CES_CACHE/worktrees`；首次自动 `clone --bare`，之后 fetch。
- `CES_CACHE` 默认是系统用户缓存目录下的 `ces`；缓存可随时删除重建。
- 待发布记录默认在 `$XDG_STATE_HOME/ces/pending`（通常 `~/.local/state/ces/pending`），`CES_STATE` 可覆盖。

## 限制

- 清理依赖 `.skills-manifest.json`：删掉该文件后，旧技能不会被自动清理。
- 清理发生在安装之后；`--dry-run` 只列出“将清理”不落盘。
- `sync` 覆盖安装目录，不保护本地改动；需要定制请改仓库。
- `builtin` 不 pin commit；要可复现就给聚合仓库打 tag，消费端 `--ref`。
- 绕过 `ces update` 直接 commit 会让 `tree_hash` 与内容不一致，`sync` 会报错。
- 私有 HTTPS/SSH 仓库交给 Git 和 credential helper；ces 不保存 token，也不会交互式读取密码。
- 技能的 status 用 `sync --dry-run` / `update --check`；工具的 status 用 `ces tool status`。
