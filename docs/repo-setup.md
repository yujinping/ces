# 从零搭一个技能仓库

目标：一个私有 Git 仓库装 `skills.lock.d/` + 自建技能；第三方技能由 registry 从官方仓库直拉。
作者在本地 workspace 改 lock 后手动提交推送；其他机器配置 repository 后 `ces sync`。

## 三个对象

| 对象 | 含义 | 配置位置 |
| --- | --- | --- |
| 集合仓库（repository） | 权威 Git 仓库，保存 lock、自建技能和仓库共享配置 | 用户配置 `[repository]` |
| 工作副本（workspace） | 作者机上的本地 checkout，仅用于 `add`、`update` 和显式 `sync --root` | `[workspace].root` 或 `--root` |
| 本机状态 | 安装目录、工具目录、机器名、镜像、`autopush` 等 | 用户配置，不进 Git |

`~/.config/ces/config.toml` 是用户配置，每台机器一份；仓库里的 `config/skills/config.toml` 只保存整个集合共享的配置（如 `[registry]`）。

## 仓库结构

```
my-skills/
├── skills.lock.d/                # 唯一清单：一技能一文件，随仓库入库
├── config/skills/config.toml     # 可选：集合站索引
└── skills/
    ├── my-skill/                 # 自建技能（builtin）
    │   └── SKILL.md
    └── vendored/                 # 可选的 vendor 副本（--vendor）
        └── SKILL.md
```

- 每个技能目录至少要有 `SKILL.md`，frontmatter 有 `name`（与目录名一致）和 `description`。
- 第三方技能默认 **不在仓库里存副本**，lock 只记官方 repo/path/commit。
- 需要长期本地定制时才用 `ces add <name> --vendor`。

## 1. 建仓库

```bash
mkdir my-skills && cd my-skills
git init -b main
mkdir -p skills config/skills
```

## 2. 仓库配置

```toml
# config/skills/config.toml
[registry]
index = "https://example.com/skills.json"
```

`[registry].index` 只用于 `add`；不配也可以直接 `add --source URL`。安装目录、工具目录、机器名等本机字段不写入仓库。

## 3. 作者机配置

```toml
# ~/.config/ces/config.toml
[repository]
repo = "git@github.com:you/my-skills.git"
ref = "main"

[workspace]
root = "~/my-skills"   # 仅 add / update / 显式 sync --root 使用

[install]
dir = "~/.agents/skills"

[tools]
dir = "~/.local/bin"
autopush = true
```

也可以用 `ces init --repo <URL> --root <DIR>` 生成用户配置；`--root` 只设置 workspace，不会 clone 仓库。

## 4. 收录第三方技能

```bash
# 集合站索引里有：直接登记，不存副本
ces add handoff

# 或手工指定上游（默认 registry）
ces add handoff --source https://github.com/yujinping/handoff.git --ref main

# 需要仓库副本（长期本地定制）
ces add handoff --source https://github.com/yujinping/handoff.git --vendor
```

`add` 只写 lock，不安装；安装由 `ces sync` 完成。旧参数 `--repo` 在一个兼容周期内仍可用，但会提示改用 `--source`。

## 5. 加自建技能

```bash
mkdir -p skills/my-skill
cat >skills/my-skill/SKILL.md <<'EOF'
---
name: my-skill
description: 一句话说明这个技能什么时候用。
---

# my-skill

按需写正文。
EOF
```

不需要手工登记；`ces update` 会扫描 `skills/`，自动写入 `source: "builtin"` 和 `tree_hash`。

## 6. 刷新 lock、提交、部署

```bash
ces update                 # registry pin + builtin hash + vendor 副本
git diff                      # 审阅 skills.lock.d/ 与 skills/
git add -A
git commit -m "chore(skills): 更新技能"
git push

ces sync                   # 从 repository 部署到安装目录
```

`update` 不碰安装目录；`sync` 不碰 lock。Git 的提交推送完全由你控制。

## 消费机（不 clone 仓库）

```toml
# ~/.config/ces/config.toml
[repository]
repo = "https://github.com/you/my-skills.git"
ref  = "main"

[install]
dir = "~/.agents/skills"
```

```bash
ces sync
```

消费机不需要 `[workspace]`；`sync` 直接读取 repository 的 ref，只装不提交。远端 push 之后，本机 `ces sync` 即可。

## 工具锁发布

```
tools.lock.d/<id>.json             # 一工具一文件
```

`ces tool upgrade`、`ces tool adopt`、`ces tool rollback` 都使用 `[repository]` 的托管裸仓库：首次自动 clone/fetch，不改 workspace，也不需要本地 clone。安装并校验成功后只提交该工具的锁文件并 push；push 失败或使用 `--no-push` 时本机升级保持有效，待发布记录保存在 `~/.local/state/ces/pending`（`CES_STATE` 可覆盖），下次可推送的命令会重试。

同一工具的锁文件在远端已被其他机器改动时报告冲突，不自动合并、不 force push。只有显式 `ces sync --root <DIR>` 才按 workspace 的清单做本地收敛。

## 日常维护

| 场景 | 做法 |
| --- | --- |
| 新增自建技能 | 建 `skills/<name>/SKILL.md` → `ces update` → Git 提交推送 |
| 删除自建技能 | 删目录 → `ces update`（会移除 lock 条目）→ Git 提交推送 |
| 升级 registry 技能 | `ces update` → Git 提交推送 → `ces sync` |
| 升级 vendor 技能 | `ces update`（本地有改动加 `--merge`）→ Git 提交推送 → `ces sync` |
| 把 vendor 改为 registry | `ces update --migrate --yes` → Git 提交推送 → `ces sync` |
| 本机部署 | `ces sync`（或 `--dry-run` 预览） |
| 检查 lock 是否最新 | `ces update --check` |
| 升级本机工具并发布锁 | `ces tool upgrade <id>`（无需 workspace） |

## 检查清单

- [ ] `skills.lock.d/` 已入库，且由 `ces update` 维护；
- [ ] `skills/<name>/SKILL.md` 的 `name` 与目录名一致；
- [ ] 第三方技能没有不必要的仓库副本（需要定制才用 `--vendor`）；
- [ ] 仓库里的 `config/skills/config.toml` 没有本机字段；
- [ ] 新机器配置 `[repository]` 后 `ces sync` 跑通过一次；
- [ ] 需要本地编辑时配置 `[workspace]` 或用 `--root`。

## 常见问题

**`add` 之后为什么没装？**
`add` 只登记 lock；运行 `ces sync` 才部署。

**`update` 之后安装目录没变？**
`update` 只刷新 lock 与仓库副本；部署用 `ces sync`。

**`sync` 报「内容与 lock 不一致」？**
自建技能绕过 `ces update` 改过，或 lock 未提交。先 `ces update`，再 `sync`。

**`sync` 会删掉我的本地文件吗？**
会覆盖 lock 中列出的技能目录；lock 之外的目录不动。安装目录如果是软链，会先删除软链再写真实目录。

**配了 `[workspace].root`，为什么 `sync` 没用它？**
`workspace` 只服务本地编辑命令。默认 `sync` 使用 `[repository]`；确需按本地 checkout 收敛时显式传 `--root <DIR>`。

**`add` 报「未配置技能集合站索引」？**
在 `config/skills/config.toml` 写 `[registry] index`，或 `add --source URL` / `--registry URL`。
