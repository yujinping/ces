# ces

Computer Environment Sync：把**技能**（`skills.lock.d/`）与 **CLI 工具**（`tools.lock.d/`）当可锁定的清单来管理。
作者机器改 lock 后自己用 git 提交推送；其他机器 `ces sync` 把本机收敛到锁版本。
`ces` 不承担 commit / push / rebase，git 的事归 git。

> v0.5.0 起命令名由 `skills` 改为 `ces`、仓库名由 `skillctl` 改为 `ces`；
> `skills.lock.d/`、`tools.lock.d/`、`config/skills/config.toml` 等数据契约不变。

## 三种技能

| 来源 | lock `source` | 内容在哪 | 谁更新 |
| --- | --- | --- | --- |
| `registry` | `"registry"` | 官方 git 仓库 `repo@commit:path` | `ces update` 解析上游 |
| `builtin` | `"builtin"` | 本仓库 `skills/<name>` | `ces update` 刷新 hash |
| `vendor` | 省略 / `"vendor"` | 本仓库 `skills/<name>`（上游副本） | `ces update` 更新副本 |

`skills.lock.d/` 是唯一清单（一技能一文件）；`ces sync` 只按它部署，不扫描、不猜测。

## 安装

```bash
curl -fsSL https://raw.githubusercontent.com/yujinping/ces/main/install.sh | sh
# -> /usr/local/bin/ces（无写权限时设 BIN_DIR=~/.local/bin）
```

或者从源码构建：

```bash
make build                                    # -> bin/ces
go install github.com/yujinping/ces@latest    # -> $(go env GOPATH)/bin/ces
go build -o /usr/local/bin/ces .
```

## 作者机

```bash
# 第三方：从集合站索引登记，不存仓库副本
# （需要 config/skills/config.toml 里有 [registry].index，或使用下面的 --repo）
ces add handoff

# 需要本地定制：在仓库保存副本
ces add handoff --repo https://github.com/yujinping/handoff.git --vendor

# 自建技能：直接建目录
mkdir -p skills/my-skill
cat >skills/my-skill/SKILL.md <<'EOF'
---
name: my-skill
description: 一句话说明。
---
EOF

# 刷新 lock：registry pin + builtin 条目 + vendor 副本
ces update

# git 自己提交推送
git add -A
git commit -m "chore(skills): 更新技能"
git push

# 部署到本机安装目录
ces sync
```

`update` 不碰安装目录；`sync` 不碰 lock。

## 消费机

`~/.config/ces/config.toml`：

```toml
[repository]
repo = "https://github.com/you/agents-skills.git"
ref  = "main"

[workspace]
root = "~/workspace/agents-skills" # 仅本地编辑使用

[install]
dir = "~/.agents/skills"
```

之后：

```bash
ces sync
```

`sync` 会：

- 从远端 `ref` 读 `skills.lock.d/`，按 lock 拉取；
- `builtin` / `vendor` 从同一个远端快照取，`registry` 从官方仓库取；
- **强制覆盖**安装目录：被管控的技能如果是软链，删除软链，写真实目录；
- **默认清理**：删除“上次由 `sync` 装过、但已不在 lock 里”的技能（靠安装目录的
  `.skills-manifest.json` 记录）；手工放进安装目录的目录不动，`--no-prune` 可关闭；
- 不合并、不备份。

## 工具同步（tools.lock.d）

CLI 工具与技能共用同一个仓库：`tools.lock.d/<id>.json` 一工具一文件，`ces sync` 把本机收敛到锁版本（可升可降）。

| manager | 解析 | 安装 |
| --- | --- | --- |
| `release` | GitHub release（`tag`/`asset`/`sums` 模板） | 下载 → sha256 校验 → 原子替换，备份 `<cmd>.bak-<旧版本>` |
| `npm` | `npm ls -g` / `npm view` | `npm i -g <pkg>@<version>`（不手改 `node_modules`） |
| `brew` | `brew info --json=v2` | 不替换；标 blocked 并提示 `brew install/upgrade <formula>` |
| `self` | 仓库 latest tag | 调 unit 里的 `self_update_cmd`（支持 `$VERSION/$OS/$ARCH/$TRIPLE` 模板） |

```bash
ces tool adopt md2x --repo yujinping/md2x   # command -v → 归类 → 读版本 → 发布锁；--check 只打印
ces tool status [--json]                    # 对比 repository 锁与本机；drift 退出 1
ces tool sync [--dry-run] [--prune]         # 收敛到 repository 锁；等价 ces sync --only tools
ces tool upgrade [id...] [--version V]      # 只升不降；安装校验后发布单工具锁（默认并发，--jobs N）
ces tool rollback <id> [--to V]             # 从 repository 历史选版本，安装后发布锁
ces self update [--check] [--version V]     # 自更新：ces-<os>-<arch> + checksums.txt
```

`tools.lock.d/rust-anything.json` 示例：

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
  "install": { "cmd": "rust-anything" },
  "verify": "rust-anything --version"
}
```

`ces` 自身也登记在同一套账里（执行 `ces tool adopt --manager self ces`，会向已配置的 repository 发布 `tools.lock.d/ces.json`）：

```json
{
  "kind": "tool",
  "id": "ces",
  "manager": "self",
  "source": { "repo": "yujinping/ces" },
  "version": "0.5.0",
  "install": { "cmd": "ces" },
  "self_update_cmd": "ces self update --version $VERSION"
}
```

### 新机器三步接入

```bash
curl -fsSL https://raw.githubusercontent.com/yujinping/ces/main/install.sh | sh
ces init --repo https://github.com/you/agents-skills.git
ces sync
```

`ces init` 写 `~/.config/ces/config.toml`（`[repository]`、可选 `[workspace]`、机器名与安装目录）；已有配置默认拒绝覆盖，加 `--force`。
`[tools].self_update = daily|always` 时，`ces sync` 前会检查并自动更新 ces 自身（`CES_NO_SELF_UPDATE=1` 关闭）。

## 命令

| 命令 | 作用 |
| --- | --- |
| `init` | 写用户配置：repository、workspace、机器名和安装目录 |
| `add` | 在 workspace 登记技能：集合站索引 / `--source` / `--vendor` / `--existing` |
| `update` | 在 workspace 刷新 lock：builtin、registry pin、vendor 副本；`--migrate` 转 registry |
| `sync` | 默认按 repository 的 lock 部署；显式 `--root` 才读 workspace |
| `tool` | 工具锁：`adopt` / `status` / `sync` / `upgrade` / `rollback` |
| `self` | 自更新：`self update [--check] [--version V]` |

```bash
ces update --dry-run      # 看计划
ces update --check        # 有变化退出 1（不写文件）
ces update --migrate      # vendor -> registry，删除仓库副本（需 --yes）
ces sync --dry-run        # 看部署计划
ces sync --repository URL # 临时覆盖集合仓库（旧 --from 仍兼容）
ces sync --dir DIR        # 临时覆盖安装目录
ces sync --no-prune       # 保留 lock 之外的已装技能
ces update --jobs 9       # 并发数（默认按 CPU 数自动，1~9）
```

`--root DIR` 只选择本地 workspace；`update` 与 `sync --only skills|tools` 支持 `--json`（同时含技能和工具时不能混用）。工具发布和默认 `sync` 不读取 workspace 作为兜底。

## lock 格式

```json
{
  "version": 2,
  "skills": [
    {
      "name": "handoff",
      "source": "registry",
      "repo": "https://github.com/yujinping/handoff.git",
      "ref": "main",
      "commit": "5c0fa1cc5207b0aa249a320bb227a764b500688c",
      "path": "skills/handoff",
      "tree_hash": "e15e...30c4"
    },
    {
      "name": "my-skill",
      "source": "builtin",
      "path": "skills/my-skill",
      "tree_hash": "9a2b...77c1"
    }
  ]
}
```

- `commit` 是 registry/vendor 的权威 pin；`builtin` 不 pin commit，跟仓库 ref 走。
- `tree_hash` 是内容摘要，用来校验安装内容与 lock 一致。
- `builtin` 的版本就是聚合仓库的 `ref`；要冻结整体版本，给仓库打 tag，消费端 `--ref v1.2.0`。

## 配置

- 集合仓库配置 `<repo>/config/skills/config.toml`（随仓库入库）只放 `[registry]` 等共享配置。
- 用户配置 `~/.config/ces/config.toml`（每台电脑一份；`--config` > `CES_CONFIG` > 默认）保存 `[repository]`、`[workspace]`、`[machine]`、`[install]`、`[tools]`。
- 优先级：命令行参数 > 用户配置；仓库里的本机旧字段在一个兼容周期内仅作后备并告警。
- 样例：[examples/config.toml](examples/config.toml)（复制到 `~/.config/ces/config.toml`）；完整字段见 [docs/usage.md](docs/usage.md#配置)。

```toml
# 用户配置 ~/.config/ces/config.toml
[repository]
repo = "https://github.com/you/agents-skills.git"
ref  = "main"

[workspace]
root = "~/workspace/agents-skills" # 仅 add/update 和显式 sync --root 使用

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

```toml
# 集合仓库 config/skills/config.toml
[registry]
index = "https://example.com/skills.json"
```

配好 `[workspace].root` 后，`ces add/update` 可在任意目录使用；默认 `ces sync` 和所有工具发布命令仍使用 `[repository]`。本地命令省略 workspace 时从当前目录向上查找。
## 注意

- `sync` 是强制部署：直接改 `~/.agents/skills` 的内容会在下次 `sync` 被覆盖；要改请改仓库里的 `skills/<name>`，跑 `update` 再 `sync`。
- `builtin` 的 `tree_hash` 由 `update` 维护；绕过 `ces update` 直接 git commit 可能导致 lock 与内容不一致，`sync` 会报错。
- `sync` 默认只清理“自己装过、且已不在 lock 里”的技能；首次运行或没有
  `.skills-manifest.json` 时只安装不删除，手工放的目录永远不动。
- 私有 HTTPS 仓库请先配置 git credential helper；ces 不会交互式询问密码。
- 上游镜像与集合仓库缓存在 `~/.cache/ces`（`CES_CACHE` 可覆盖），删除后会重建；待发布状态在 `~/.local/state/ces`（`CES_STATE` 可覆盖）。

## 文档

- [docs/usage.md](docs/usage.md)：lock、update、sync、工具同步、配置与限制
- [docs/spec-tools.md](docs/spec-tools.md)：tools 同步完整 spec
- [docs/repo-setup.md](docs/repo-setup.md)：从零搭一个技能仓库
- [docs/registry.md](docs/registry.md)：集合站索引格式

## 开发

```bash
make build   # bin/ces
make e2e     # 本地 file:// 仓库跑完整场景
make check   # vet + test + e2e
make install # -> /usr/local/bin/ces（BIN_DIR 可覆盖）
```

版本号取自 git tag，构建时注入；发版打 `v*` tag。

## License

MIT
