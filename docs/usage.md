# 使用说明

技能侧有三条功能命令，另有 `init`、`tool`、`self` 负责新机器接入与 CLI 工具同步：

| 命令 | 只做什么 | 不做什么 |
| --- | --- | --- |
| `add` | 登记技能到 `skills.lock.d/<name>.json`；`--vendor` 才写仓库副本 | 不碰安装目录 |
| `update` | 刷新 lock（registry pin、builtin hash、vendor 副本） | 不碰安装目录 |
| `sync` | 按 lock 部署到安装目录，强制覆盖 | 不更新 lock、不提交 |

git 的 commit / push / rebase 由作者自己完成。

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
ces init --root ~/workspace/agents-skills   # 把仓库根写进用户配置（等同默认 --root）
ces init --repo ... --force   # 覆盖已有 ~/.config/ces/config.toml
```

- 写 `--config` > `CES_CONFIG` > `~/.config/ces/config.toml`；文件已存在且没 `--force` 时退出 2。
- 写入 `root`（给了 `--root` 时）、`[machine] name`、`[remote] repo/ref`（给了 `--repo` 时）、以及可选的 `[install]` 目录。
- 新机器三步：`install.sh` → `ces init --repo ...` → `ces sync`。

## add

```bash
# 从集合站索引解析（默认 registry，不存仓库副本）
ces add handoff

# 临时指定索引地址
ces add handoff --registry https://example.com/skills.json

# 手工指定上游；默认 registry，--vendor 才在仓库保存副本
ces add handoff --repo https://github.com/yujinping/handoff.git --ref main
ces add handoff --repo ... --ref main --vendor

# 上游目录不在 skills/<name>
ces add handoff --repo ... --path path/to/skill

# 只登记已有目录（隐含 --vendor）
ces add handoff --repo ... --existing

# 重新登记 / 改 ref
ces add handoff --repo ... --ref v0.2.5 --force
```

- 省略 `--repo` 时读仓库配置 `[registry].index`，默认 `ref=main`、`path=skills/<name>`。
- 会校验上游 `SKILL.md` 的 frontmatter（`name` 一致、`description` 非空且 ≤1024 字符）。
- `add` **不安装**；装由 `ces sync` 负责。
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
# 作者机：读本地仓库 lock，部署到安装目录
ces sync
ces sync --dir /tmp/skills --dry-run

# 消费机：读远端仓库 lock，部署到安装目录
ces sync --from https://github.com/you/agents-skills.git --ref main
ces sync                    # 用 ~/.config/ces/config.toml 的 [remote]
```

- **作者模式**：当前目录（或 `--root`）能找到技能仓库时，用本地 lock；
  `builtin/vendor` 从仓库 `skills/<name>` 复制，`registry` 从官方仓库按 pin 拉取。
- **消费模式**：`--from` 或用户配置 `[remote].repo` 时，从远端 `ref` 的一个 commit
  读 lock + `builtin/vendor` 快照；`registry` 从官方仓库拉取。
- **强制部署**：目标已存在就替换；目标或安装根是软链时，先删除软链，再写真实目录。
- **默认清理**：只删“上次 `sync` 装过、本次 lock 已没有”的技能；托管集合记在
  安装目录的 `.skills-manifest.json`，没有该文件时只安装不删除；`--no-prune` 关闭清理。
- 不合并、不备份。
- `builtin` 会校验 `tree_hash` 与 lock 一致；不一致会报错并提示先 `update`。
- 只读消费：直接改安装目录的内容，下次 `sync` 会被覆盖。

`sync` 不更新 lock，也不提交。作者流程是：

```bash
ces update
git add -A && git commit -m "..." && git push
ces sync
```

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
ces tool status [--json]                 # 有 drift 退出 1
ces tool sync [--dry-run] [--prune]      # 可升可降，等价于 ces sync --only tools
ces tool upgrade [id...] [--version V] [--no-push] [--dry-run] [--jobs N]
ces tool rollback <id> [--to V] [--dry-run]
```

- `adopt`：`command -v` → 解析真实路径 → 按 `node_modules/` 归 npm、`Cellar/` 或 `/opt/homebrew/` 归 brew、
  其他归 release → 读 `--version` → 生成 lock。release 会从 GitHub release 推断 `tag/asset/sums` 模板；
  推不出时用 `--repo/--tag/--asset/--sums` 指定。`--check` 只打印 JSON 不写文件。
- `ces tool adopt --manager self ces` 会默认填 `source.repo = yujinping/ces` 和
  `self_update_cmd = "ces self update --version $VERSION"`，把 ces 自身登记进同一套账。
- `upgrade`：只升不降；成功后写锁、`git pull --rebase --autostash`、commit、push（`--no-push` 只提交），
  push 失败写 `.git/ces-pending/<id>.json`，下次 `sync` 自动重试。多个工具默认按 CPU 并发（`--jobs N` 可指定 1~9），
  每个工具开跑前先在 stderr 打一行 `[i/n] id（manager）` 提示；单个工具内部「查最新版本（Resolve）」和
  「读本机版本（Probe）」也并发跑。写锁和 git 操作同一仓库内串行，避免 index.lock 互踩。
- `upgrade` / `sync` / `self update` 查版本和取校验和都不经过 GitHub API：latest tag 读
  `github.com/<repo>/releases/latest` 的跳转，校验和/资产用 `github.com/<repo>/releases/download/<tag>/<file>`
  （可加 `[tools].mirror` 前缀）；只有 `tool adopt` 推断模板时会打 API（匿名限 60 次/小时，
  设 `GITHUB_TOKEN` / `GH_TOKEN` 可提高配额；token 只发给 `api.github.com`，不发给镜像）。
- `rollback`：沿 `tools.lock.d/<id>.json` 的 git 历史找上一版（或 `--to V`）写回，再 `sync --only tools`；
  不做复杂历史遍历，也不自动提交。
- `sync` 只对 `release` 懒补 `artifacts[platform]`；`.tools-manifest.json` 只记录由本工具装的 release 工具，
  `--prune` 只删 manifest 里的。

## self update

```bash
ces self update --check         # 有更新退出 1，已最新退出 0
ces self update                 # 下载、校验、原子替换、exec 重跑
ces self update --version 0.4.0 # 锁定版本（也支持降级）
```

- 来源固定 `yujinping/ces` release：资产 `ces-<os>-<arch>`，校验和取 `checksums.txt`。
- sha256 不匹配或下载失败时原二进制不变、退出 2。
- `[tools].self_update = off|daily|always`（读仓库配置；没找到本地仓库时读用户配置）：`sync` 前自动检查；`daily` 用 24h 缓存
  （`$CES_CACHE/self-update.json` 或 `~/.cache/ces/self-update.json`），失败只告警不阻断；
  `CES_NO_SELF_UPDATE=1` 关闭自动检查，`--dry-run` 不触发。

## 配置

两个配置文件，读的地方不同：

- 仓库配置 `<repo>/config/skills/config.toml`（随仓库入库）：`add`、本地 `sync`、`tool *` 读它（`sync` / `tool *` 可用 `--config` 换成别的文件）。
- 用户配置 `~/.config/ces/config.toml`（每台电脑一份，不进 git；`--config` > `CES_CONFIG` > 默认）：找仓库根用的 `root`、消费端 `sync` 的 `[remote]` / `[install]`、`ces self update`。
- 样例：[examples/config.toml](../examples/config.toml)（复制到 `~/.config/ces/config.toml`）。

仓库配置：

```toml
[install]
dir = "~/.agents/skills"                   # 本地 sync 的技能安装目录

[registry]
index = "https://example.com/skills.json"  # ces add 用

[machine]
name = "mac-mini"                          # tools 的 machines 过滤 / updated_by；省略用主机名

[tools]
dir = "~/.local/bin"                       # 工具默认安装目录
autopush = true                            # tool upgrade 成功后自动 commit + push
github_api = "https://api.github.com"
mirror = ""                                # 可选下载镜像前缀
self_update = "daily"                      # off | daily | always：本地 sync 前自动检查 ces 自身
```

用户配置：

```toml
root = "~/workspace/agents-skills"         # 仓库根，等同 --root

[remote]                                   # 消费端：没有本地仓库时 sync 从远端拉
repo = "https://github.com/you/agents-skills.git"
ref  = "main"

[install]
dir = "~/.agents/skills"                   # 消费端 sync 的技能安装目录

[machine]
name = "mac-mini"                          # 工具锁冲突合并的 merged-by；省略用主机名

[tools]
github_api = "https://api.github.com"      # ces self update 查 release 用
mirror = ""                                # ces self update 的下载镜像前缀
self_update = "daily"                      # 没找到本地仓库时，sync 前自动检查 ces 自身
```

优先级：命令行参数 > 配置文件 > 内置默认值。

| 配置 | 覆盖参数 |
| --- | --- |
| `root`（用户） | `--root` |
| `install.dir` | `--dir` |
| `remote.repo` | `--from` |
| `remote.ref` | `--ref` |
| `registry.index`（仓库） | `add --registry` |

`root` 是每台电脑自己的仓库根：配一次之后，`add` / `update` / `sync` / `tool *` 在任意目录
都不必再带 `--root`。解析顺序：`--root` > 配置 `root` > 从当前目录向上查找。
配置的 `root` 指不到仓库时直接报错，不会悄悄回落到别的仓库。
`ces init --root DIR` 会把 `root` 写进用户配置。

用户配置里的 `[registry]`、`[tools].dir`、`[tools].autopush` 不生效；这些只在仓库配置里读。

`--dry-run` / `--merge` / `--check` 这类行为开关不进配置。

## 镜像缓存

每个上游仓库在缓存目录下保留 bare mirror：

- 默认 `os.UserCacheDir()/ces/mirrors/<repo 哈希前 8 字节>.git`；
- `CES_CACHE=/path` 可覆盖（缓存写到 `/path/mirrors`）；
- 只用于 `git archive` / `git show`，不产生工作区；
- 删掉没关系，下次重建。

## 限制

- 清理依赖 `.skills-manifest.json`：删掉该文件后，旧技能不会被自动清理。
- 清理发生在安装之后；`--dry-run` 只列出“将清理”不落盘。
- `sync` 覆盖安装目录，不保护本地改动；需要定制请改仓库。
- `builtin` 不 pin commit；要可复现就给聚合仓库打 tag，消费端 `--ref`。
- 绕过 `ces update` 直接 commit 会让 `tree_hash` 与内容不一致，`sync` 会报错。
- 私有 HTTPS 仓库需要先配 git credential helper；ces 不会交互式要密码。
- 技能的 status 用 `sync --dry-run` / `update --check`；工具的 status 用 `ces tool status`。
