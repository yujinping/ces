# spec：阶段 4 —— 自更新、rollback 与闭环

> 历史文档：v0.4.0 及之前的命令名为 `skills`、仓库名 `skillctl`。

状态：已实现（见 `docs/plan-stage4.md`）· 2026-12-15 · 上游 `docs/spec-tools.md` / `docs/plan-tools.md`

阶段 4 把 tools 同步的最后一环补齐：`skills` 自己也能被同一套锁管理，新机器三步接入，
升级错了能回滚，版本号与文档收口到可发布状态。

## 1. 目标

1. `skills init`：新机器一条命令写出 `~/.config/skills/config.toml`（remote + 机器名）。
2. `skills self update [--check] [--version V]`：从 `yujinping/skillctl` release 下载
   `skills-<os>-<arch>` → `checksums.txt` 校验 sha256 → 原子替换自身 → `exec` 重跑原命令。
3. `sync` 前自动自更新：`[tools].self_update = off|daily|always`；`SKILLS_NO_SELF_UPDATE=1` 关闭；
   失败只告警不阻断；`--dry-run` 不触发、不写缓存。
4. `skills tool rollback <id> [--to V]`：沿该锁文件的 git 历史取上一版写回，再 `sync --only tools`。
5. `self` driver 支持更新命令里的 `$VERSION/$OS/$ARCH/$TRIPLE` 模板展开，使
   `tools.lock.d/skills.json` 可以精确锁定 skills 自己。
6. 文档收口：README「工具同步」、`docs/usage.md` 命令说明、`docs/spec-tools.md` 状态；
   版本号升到 `0.4.0`。CI 已有 `gofmt -l` 与 `make check`（vet + test + e2e），无需改动。

## 2. 非目标

- Windows 自替换：明确报错「请手动更新」，不尝试替换正在运行的 `.exe`。
- `rollback` 不做多步/分支历史遍历：只沿 `HEAD` 可达、碰过该文件的提交找版本。
- 不做发布自动化改造：`release.yml` 已经生成 `skills-<os>-<arch>` 与 `checksums.txt`。
- 不引入第三方依赖，沿用 stdlib + `BurntSushi/toml`。

## 3. 方案选择

**A. 复用 `releaseDriver` 的 GitHub 访问 + `self` driver 的官方命令（采用）**
- `self update` 用 `newReleaseDriver(cfg).fetchRelease` 查 release（自动吃 `SKILLS_GH_API` /
  `SKILLS_GH_MIRROR`，测试用 `httptest` 或本地 HTTP 假源即可）；校验和复用 `sumsLookup`。
- `tools.lock.d/skills.json` 走已有 `self` driver，更新命令写成
  `skills self update --version $VERSION`；sync/upgrade 会自动展开 `$VERSION`。
- 代价：需要给 `selfDriver.Apply` 加一行模板展开；`skills.json` 的版本要跟随 release。

**B. 新写一套独立 HTTP 下载器**
- 与 `releaseDriver` 重复处理 API/镜像/校验和；放弃。

**决定**：采用 A。`self update` 只负责「查 release → 校验 → 原子替换 → 重跑」，
不直接改动任何锁文件；锁文件由 `tool adopt`/`tool upgrade`/`rollback` 维护。

## 4. 命令与语义

### 4.1 `skills init`

```bash
skills init [--repo URL] [--ref REF] [--dir DIR] [--machine NAME] [--tools-dir DIR] [--config FILE] [--force]
```

- 目标文件：`--config` > `SKILLS_CONFIG` > `~/.config/skills/config.toml`。
- 文件已存在且没有 `--force` → 退出 2，绝不覆盖。
- 写入字段：`[machine] name`（默认主机名）、`[remote] repo/ref`（repo 非空时写，ref 默认 main）、
  `[install] dir`（给了 `--dir` 才写）、`[tools] dir`（给了 `--tools-dir` 才写）。
- 写前用 `loadConfigAt` 自检，tmp + rename 原子落盘。
- `--json` 输出 `{path, repo, ref, machine, install_dir, tools_dir}`。

### 4.2 `skills self update`

```bash
skills self update [--check] [--version V] [--config FILE] [--json]
```

- 仓库固定 `yujinping/skillctl`；资产 `skills-<os>-<arch>`（Windows 带 `.exe`）；
  校验和取 release 资产 `checksums.txt`，用 `sumsLookup` 查同名行。
- `--version V`：取 tag `vV`（已带 `v` 则原样），用于锁定版本/降级；缺省取 latest。
- 已安装版本（`main.version`）与目标相同 → 退出 0，不下载、不替换（防止 `exec` 重跑循环）。
- `--check`：只查询并打印，不下载；有更新退出 1，已是最新退出 0，出错退出 2。
- 更新：下载到可执行文件同目录临时文件 → 边写边算 sha256 → 不匹配删除临时文件并退出 2，
  原二进制不动 → chmod 0755 → rename 替换（先 `EvalSymlinks`，替换真实文件）。
- 替换后 `exec` 重跑原命令（Unix `syscall.Exec`；Windows 直接报错不支持）。
- `SKILLS_NO_SELF_UPDATE=1` 只关闭 `sync` 前的自动检查，不影响手动 `self update`。

### 4.3 `sync` 前自动自更新

- 在 `cmdSync` 分发前执行；`--dry-run` 跳过；`SKILLS_NO_SELF_UPDATE` 非空跳过；`self_update=off` 跳过。
- 缓存：`$SKILLS_CACHE/self-update.json`（缺省 `os.UserCacheDir()/skills/self-update.json`），
  内容 `{checked_at, latest}`。`daily` 24 小时内不重复查询；`always` 每次都查。
- 查到更高版本：`applySelfUpdate` 替换本机二进制 + 写缓存，然后 `exec` 重跑当前 `skills sync` 命令
  （`exec` 失败则继续用当前进程执行 sync）。
- 任何失败（网络、校验、写盘）只在 stderr 打一行提示，绝不阻断 sync。
- 查询失败也写 `checked_at`（`latest` 留空），避免断网时每次 sync 都卡超时。

### 4.4 `skills tool rollback`

```bash
skills tool rollback <id> [--to V] [--root DIR] [--config FILE] [--dir DIR] [--dry-run]
```

- 读 `tools.lock.d/<id>.json`；不在锁里 → 退出 2。
- `git log --format=%H -- tools.lock.d/<id>.json` 列出碰过该文件的提交（新→旧）。
- 无 `--to`：以 HEAD 里该文件解析出的版本为基线，取第一个 `Version` 不同的历史提交。
- 有 `--to V`：取第一个 `Version == V` 的历史提交；等于当前版本则提示并退出 0。
- 找不到 → 退出 2，并提示「没有可回滚的历史版本」。
- 写回目标 Unit（原子写，校验）；`--dry-run` 只打印不做任何写操作。
- 写回后调用 `cmdToolSync`（等价 `sync --only tools`），转发 `--root/--config/--dir`；
  sync 失败则返回其退出码（锁已回滚，提示用户处理）。
- 不自动提交：提交仍归 git / 用户。

### 4.5 `tools.lock.d/skills.json` 与 `self` driver

- `selfDriver.Apply` 在执行 `self_update_cmd` 前用 `expandTemplate` 展开
  `$VERSION/$OS/$ARCH/$TRIPLE`（`$VERSION` 取 `u.Version`），再交给 `sh -c`。
- 在技能仓库登记 skills 自身：

```json
{
  "kind": "tool",
  "id": "skills",
  "manager": "self",
  "source": { "repo": "yujinping/skillctl" },
  "version": "0.4.0",
  "install": { "cmd": "skills" },
  "self_update_cmd": "skills self update --version $VERSION"
}
```

- `skills tool adopt skills --manager self [--repo yujinping/skillctl]` 在没给
  `--self-update-cmd` 时自动填上 `skills self update --version $VERSION`（repo 缺省
  `yujinping/skillctl`），避免手写。
- `skills sync` 对 `self` 工具：Probe 比版本 → 不同则调更新命令 → Verify 再查版本。

## 5. 验收

1. `skills init --repo ...` 写出可被 `loadConfig` 读回的配置；重复执行不覆盖（除非 `--force`）。
2. `skills self update --check` 对本地 HTTP 假源：有更新退出 1、已最新退出 0；
   `--version` 能真实替换临时可执行文件并校验 sha256；篡改资产时旧文件不变。
3. `sync` 在 `self_update=daily` 且缓存过期时自动更新；`SKILLS_NO_SELF_UPDATE=1` 时不查；
   网络错误只告警，sync 正常完成。
4. 两次提交 v1→v2 后 `skills tool rollback demo` 把锁和磁盘都退回 v1；
   `--to` 可指定更早版本；`--dry-run` 零写入。
5. `skills tool adopt --manager self skills` 生成可直接被 self driver 使用的 Unit。
6. `gofmt -l`、`go vet`、`go test ./...`、`./e2e.sh` 全绿；文档与版本号更新。
