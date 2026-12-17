# spec：repository 与 workspace 分离

状态：已实现 · 2026-12-17 · 基线 `v0.6.0` · 取代 `docs/spec-tools.md` 中目录职责、配置归属与同工具冲突合并的规则

## 1. 问题与原则

当前 `--root` 被解析成所有命令共用的仓库根。`ces tools upgrade` 因此必须先有一份本地 clone，再在这份 clone 里写锁、commit、push；消费端 `sync` 却使用用户配置里的 `[remote].repo`。同一台机器可能有两套“仓库”，而且 `tools upgrade` 看不到用户配置指定的消费仓库。

`root` 只是文件系统中的一份工作副本的位置。它不能表示权威仓库，也不能决定某台机器应该向哪里发布工具版本。权威仓库由 Git 地址和 ref 表示。

本 spec 采用三个彼此独立的对象：

| 对象 | 含义 | 存放位置 |
| --- | --- | --- |
| 集合仓库（repository） | 保存 `skills.lock.d/`、`tools.lock.d/` 和仓库配置的权威 Git 仓库 | 用户配置中的 Git 地址和 ref |
| 工作副本（workspace） | 人用于编辑、检查和提交的本地 checkout | `--root` 或用户配置的 workspace root |
| 本机状态 | 已安装的工具、安装目录、机器名、镜像、待发布的本地变更 | 本机，不进仓库 |

一条规则贯穿所有命令：

> **命令要读写权威清单时使用 repository；命令要编辑一份本地 checkout 时使用 workspace。二者不能互相兜底。**

`add` 和 `update` 会产生供人检查、编辑和手动提交的工作区改动，所以使用 workspace。`tools upgrade`、`tools adopt`、`tools rollback`、`tool status`、`tool sync` 和 `sync` 以权威清单为目标，所以使用 repository。

## 2. 配置归属

用户配置保存本机选择和本机状态，默认路径仍为 `~/.config/ces/config.toml`：

```toml
[repository]
repo = "git@github.com:you/agents-skills.git"
ref = "main"

# 仅本地编辑命令使用；不参与 tools upgrade / sync 的仓库选择。
[workspace]
root = "~/workspace/agents-skills"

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

仓库配置仍位于 `<repo>/config/skills/config.toml`，只保存整个集合共用的数据和行为：

```toml
[registry]
index = "https://example.com/skills.json"
```

安装目录、工具目录、机器名、镜像、GitHub API 和 `autopush` 都是本机选择，不得写入仓库配置。`sync` 和工具命令从 repository 的托管副本读取仓库配置，从用户配置读取本机设置。两边不再把同一个 `config` 结构叠加后取其中一个值。

仓库地址支持 Git 能读取的 SSH、HTTPS、本地路径和 `file://` 地址。认证完全交给 Git 和用户已有的 credential helper，`ces` 不保存或传递访问令牌。没有凭据时按普通 Git 错误处理。

`ref` 默认 `main`。只读命令可以使用分支、tag 或 commit；会向仓库写锁的命令要求它是可写的分支。tag 和固定 commit 在安装前直接拒绝，不能先升级本机再发现无法发布。

## 3. 命令边界

| 命令 | 使用的仓库 | `--root` | 是否自动写 Git |
| --- | --- | --- | --- |
| `add` | 本地 workspace | 需要，可由 `[workspace].root` 提供 | 否；留下可检查、可编辑的未提交改动 |
| `update` | 本地 workspace 中的 builtin 技能及上游 registry | 需要，可由 `[workspace].root` 提供 | 否 |
| `sync` | 默认使用 repository；显式 `--root` 时改用该 workspace | 可选，仅作显式本地模式 | 否 |
| `tools upgrade` | repository 的托管副本 | 不接受 | 成功升级后发布锁文件 |
| `tools adopt` | repository 的托管副本 | 不接受 | 与 upgrade 使用同一发布流程 |
| `tools rollback` | repository 的托管副本 | 不接受 | 与 upgrade 使用同一发布流程 |
| `tools sync` | repository | 不接受 | 否 |
| `tool status` | repository 的最近一次成功读取结果，必要时先 fetch | 不接受 | 否 |

配置过 `[workspace].root` 不等于要求所有命令使用它。`sync` 只有在命令行明确给出 `--root` 时才进入本地模式；从当前目录向上查找仓库也只能用于本地编辑命令。否则一份过期的 checkout 会悄悄改变机器的同步目标。

repository 和写命令支持 `--repository URL`、`--ref REF` 临时覆盖用户配置。`sync --from` 作为旧参数继续接受，但语义与 `--repository` 相同并给出弃用提示。

`add` 当前用于技能上游的 `--repo` 改名为 `--source`，避免与集合仓库混淆。旧 `--repo` 在一个兼容周期内仍可用，并提示新名字。

`--config` 只选择用户配置文件，对应 `--config` > `CES_CONFIG` > 默认路径。仓库配置固定从 checkout 的 `config/skills/config.toml` 读取，不能再由用户配置参数代替。

## 4. repository 访问层

repository 的身份是规范化后的 Git 地址与 ref。规范化只做地址解析所需的确定性处理，例如协议和主机名大小写；不得改变路径大小写、消除可能影响语义的路径，或解析、展开凭据。同一个身份无论来自用户配置还是命令行覆盖，都使用同一个托管副本。

只读操作可以直接从 Git archive 或一次性读取结果取得文件，不必 clone。凡是需要 commit 和 push 的操作使用以下两层缓存：

- 裸仓库：`<cache>/repositories/<repository-id>.git`。缓存根默认是系统用户缓存目录下的 `ces`，可用 `CES_CACHE` 覆盖。首次 `git clone --bare`，之后只做 fetch。
- 一次操作专用的 worktree：`<cache>/worktrees/<repository-id>/<operation-id>`。它从本次读取到的 commit 创建，不带用户 workspace 的未提交文件、分支和 Git 配置状态。

缓存目录由 repository 地址的稳定哈希命名，不把完整地址或凭据放进路径。缓存不是权威数据，可以随时删除并重建。操作成功后删除临时 worktree；需要人工处理冲突时保留并在输出中给出路径。

对同一 repository 的发布必须持有跨进程互斥锁。进程内互斥只能避免一个命令里的 goroutine 抢 Git index，不能避免两个 `ces` 进程同时 publish。不同 repository 可以并行；同一 repository 的 fetch、改写、rebase、commit 和 push 串行。

所有 Git 命令直接传 argv，不通过 shell 拼接地址、ref、工具 ID 或版本。写入固定路径的锁文件，不能接受仓库里的路径穿越或符号链接指向工作树之外。

## 5. `tools upgrade` 的完整流程

`ces tools upgrade codex` 不需要本地 clone，也不读取 `[workspace].root`：

1. 从用户配置和本次参数确定 repository 与 ref，检查 ref 可写。没有 repository 时直接报错，不猜当前目录。
2. 在 repository 互斥锁内确保裸仓库存在，fetch 配置的 ref，记录基础 commit，并从该 commit 读取 `tools.lock.d/codex.json`；取得快照后释放锁，不把安装过程放在互斥区里。
3. 在本机执行 Resolve、Probe 和 Plan。已安装版本不低于目标版本时仍先检查本机是否存在该工具的待发布记录，避免待发布版本被“已升级”判断跳过。
4. 对每个实际要安装或升级的工具，先在本机持久状态中记下目标 Unit、原版本、工具 ID、repository 身份、ref 和基础 commit，再并发执行 Apply 与 Verify。安装失败时由 driver 保持或恢复原安装状态，并删除对应记录。
5. 安装和校验成功后，在干净 worktree 中只改写该工具的锁文件并提交，提交信息保持 `chore(tools): bump <id> <from> -> <to>`。
6. 重新取得 repository 互斥锁并 fetch 最新 ref。其他工具只改了别的锁文件时，将提交 rebase 到新提交后重试 push；不是用 force push。同一个工具的锁文件在基础 commit 之后也被远端改过时停止发布，保留本地安装和待发布记录，报告冲突。
7. push 成功且远端 ref 已包含该提交后，清除本机待发布记录并删除 worktree。只有这一步完成才算发布成功。

多个工具的下载、安装和校验可以按 `--jobs` 并发。repository 的 fetch、锁文件提交和发布按 repository 串行，不把一批工具合成一个无法单独诊断的提交。不同仓库不受同一个锁影响。

`--dry-run` 可以更新 Git 缓存以读取最新清单，但不安装工具、不创建可提交 worktree、不写待发布记录、不产生 commit 或 push。计划通过只表示预计会执行的动作。

## 6. 本机待发布记录

“本机已经升级”和“权威仓库已经记录该版本”是两个事实。Git 仓库与本机文件系统之间不存在原子事务，因此允许暂时只完成前者，但必须留下可恢复的持久记录，不能依赖临时 worktree 或 `.git/ces-pending/` 这种随缓存删除而消失的位置。

待发布记录存放在本机状态目录，内容至少包含 repository 身份、ref、工具 ID、目标 Unit 的完整内容、原版本、基础 commit 和创建时间。记录在修改本机安装前创建，状态从 `applying` 进入 `installed`，push 成功后删除。

下一次 `tools upgrade`、`tools adopt`、`tools rollback`、`tools sync` 或 `sync` 处理到同一工具时，必须先处理已有记录：

- 本机安装仍是记录的目标版本，且 repository/ref 未改变：重新进入 publish，成功后继续命令。
- 远端锁文件除 `updated_by` / `updated_at` 外已经等于目标 Unit：说明另一次重试已经发布，只清除记录。
- 本机版本被人改动：不覆盖本机，也不发布旧目标，报告可执行的下一步。
- 用户改了 repository：不把旧仓库的记录推到新仓库；记录保留在原仓库身份下并明确报告。
- 远端同一工具已经变化：按冲突停止，不自动选“更高版本”，也不覆盖任一方。需要人先决定保留哪个版本，再重试。

实际 push 失败时命令返回非零，但安装保持已验证的新版本，记录等待重试。`--no-push` 或用户配置 `autopush = false` 时，命令完成安装和待发布记录后返回 0，并明确显示“仅本机、尚未发布”；下一次允许 push 的命令负责完成发布。

`sync` 不处理有未解决待发布记录的工具，不能把刚升级的本机版本直接降回旧锁。其余工具和技能继续收敛，整条命令最终返回非零。

这条规则也取代 `docs/spec-tools.md` 第 6 节“同工具并发升级取较高版本并合并 artifacts”的规则。两个机器分别验证了不同版本，不能由一个通用规则判断哪份本机结果应该成为全局结果。

`tools adopt` 和 `tools rollback` 复用 repository 访问层、仓库互斥、待发布记录和发布规则，但不复用 `tools upgrade` 的版本比较与安装计划；它们各自决定目标 Unit 和本机动作。

## 7. 读取与收敛

`sync` 的默认数据源是用户配置的 repository，不再受当前目录或 `[workspace].root` 影响。只读场景可以直接读取该 ref 对应 commit 的文件树，不必为了同步而保留 clone。需要从图历史取版本的操作复用 repository 访问层。

`tools sync` 是 `sync --only tools` 的快捷入口，与 `sync` 使用相同的 repository、ref 和本机待发布记录规则。它把本机收敛到权威锁；允许降级，但必须先处理或阻止待发布工具。用户显式传 `--root` 时，可以按给定 workspace 的清单做本地收敛；该模式不写仓库，也不改变默认的 repository 目标。

`tool status` 先判断本机待发布记录，再比较本机安装与 repository 中的锁。状态至少能区分同步一致、落后、领先但未发布、待发布冲突和无法读取仓库，不能把“本机领先且尚未 push”简单显示成可被 `sync` 降级的普通 drift。

## 8. 兼容与迁移

`skills.lock.d/`、`tools.lock.d/`、`config/skills/config.toml`、manifest 文件以及 Unit 和 driver 数据契约不变。发布流水线和安装脚本不变。

旧配置按下表迁移。新值存在时始终优先：

| 旧位置 | 新位置 | 行为 |
| --- | --- | --- |
| 用户配置 `[remote].repo/ref` | 用户配置 `[repository].repo/ref` | 继续识别，并提示迁移；`sync` 和工具命令使用同一组值 |
| 用户配置顶层 `root` | 用户配置 `[workspace].root` | 只对本地编辑命令生效，并提示迁移 |
| 仓库配置中的 `[install].dir`、`[machine].name`、`[tools]` 本机字段 | 用户配置同名或对应字段 | 兼容期作为本机配置的后备值并提示迁移；不得因为仓库里有这些字段就忽略用户配置 |
| `add --repo` | `add --source` | 旧参数只在该兼容期内表示上游来源并给出提示 |
| `sync --from` | `--repository` | 仍是只读来源覆盖，不进入本地 workspace 模式 |

仓库配置中的旧本机字段必须在输出中明确指出来源文件，避免同名配置在两个文件里生效却看不出来。新 `init` 只把仓库地址写入 `[repository]`，把 workspace root 写入 `[workspace]`，其余本机选择写入用户配置；`init --root` 保留为设置 workspace 的旧参数，不触发 clone。

这是一次命令行职责修正，不只是 `--root` 的解析顺序调整。脚本如果依赖“当前目录或 root 自动决定工具发布仓库”，行为会变成必须配置 repository 或在命令上给 `--repository`；错误信息必须直接说明这一点。

## 9. 非目标

- 不增加多个 repository profile；一个用户配置只指定一个默认集合仓库，单次命令可以覆盖地址和 ref。
- 不自动创建分支、Pull Request 或绕过分支保护。push 被拒绝时进入待发布状态。
- 不自动解决同一工具在远端的不同版本，不做语义合并，不 force push。
- 不把 `add`、`update` 变成自动 commit/push 的命令。
- 不改变工具 driver 的解析、下载、校验和安装语义，不改锁文件格式。
- 不管理 Git 凭据、SSH key 或代用户登录远端。
- 不自动卸载仓库清单之外的任何本机工具。

## 10. 验收标准

1. 机器没有本地 clone，用户配置了 `[repository]`。执行 `ces tools upgrade codex` 会创建内部裸仓库和临时 worktree，升级并验证本机工具，更新单个锁文件、commit、push，然后清理 worktree；全程不需要 `--root`。
2. 第二次执行复用缓存并 fetch 新 ref，不重新 clone。远端只修改了另一工具的锁文件时，当前提交自动 rebase 后 push；远端也修改了同一工具的锁文件时不覆盖，保留本机安装和可重试记录。
3. push 因网络、认证或分支保护失败时，命令非零退出，本机升级结果和待发布记录不丢失。下一次可 push 的命令完成发布；期间 `sync` 不降级该工具，并报告未解决记录。
4. `[workspace].root` 指向一个过期或不同的 checkout 时，`tools upgrade`、`tools sync` 和默认 `sync` 仍只使用 `[repository]`。只有本地编辑命令或显式的 `sync --root` 使用 workspace。
5. `ces add demo --source <upstream> --root <workspace>` 在该 checkout 留下未提交改动，不自动 clone、commit 或 push。只配置 repository 而没有 workspace 时，`add` 给出需要 `--root` 的明确错误。
6. repository 的 ref 是只读的 tag 或 commit 时，`tools upgrade` 在安装前失败。默认 `main` 以及任何可写分支可以发布。
7. 两台机器上的两个 `ces` 进程同时发布同一个 repository：不同工具都成功，同一工具由远端文件版本检查产生一个成功和一个冲突，不发生覆盖或丢失。
8. 本机目录、机器名、镜像和 `autopush` 只从用户配置读取。仓库里残留旧字段时，兼容期采用明确的后备顺序并告警；新生成的仓库配置不再包含本机字段。
9. `--dry-run` 不改安装、不写待发布记录、不创建提交、不 push；`--no-push` 保存可恢复的本机待发布记录并明确报告尚未发布。
10. `go test ./...` 与 `make check` 全绿。测试用本地裸 Git 仓库模拟远端，覆盖首次 clone、缓存复用、无关改动重试、同文件冲突、push 失败恢复、read-only ref、workspace 隔离和两个独立进程发布；不能只测试一个进程内加锁的路径。
