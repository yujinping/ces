# spec：改名 `ces`（Computer Environment Sync）

状态：待实施（见 `docs/plan-ces.md`）· 2026-12-16 · 基线 `v0.4.0` · 取代命令名 `skills` / 仓库名 `skillctl`

> 历史设计：本文中的 `.git/ces-pending/` 已被 `docs/spec-repository.md` 取代，待发布记录现保存在
> `~/.local/state/ces/pending`（`CES_STATE` 可覆盖）。

项目现在同时管**技能**（`skills.lock.d/`）与 **CLI 工具**（`tools.lock.d/`），可执行文件却还叫
`skills`、仓库叫 `skillctl`。统一改名为 `ces`（Computer Environment Sync）。

## 1. 目标

1. 可执行文件与命令名 `ces`；仓库与 Go module 改为 `github.com/yujinping/ces`。
2. release 资产 `ces-<os>-<arch>`（Windows 加 `.exe`）；`checksums.txt`、`install.sh` 不变名。
3. CLI 自身状态改名：`~/.config/ces/config.toml`、`~/.cache/ces/`、`CES_*` 环境变量、
   `.git/ces-pending/`、临时/staging 前缀 `.ces-`；HTTP `User-Agent: ces/<version>`。
4. 自更新固定仓库 `yujinping/ces`；`tool adopt --manager self ces` 默认
   `source.repo = yujinping/ces`、`self_update_cmd = "ces self update --version $VERSION"`。
5. 版本升到 `0.5.0`；README / docs 收口。

## 2. 非目标（明确不改）

- **技能仓库与安装目录的数据契约一律不动**：`skills.lock.d/`、`tools.lock.d/`、`skills/<name>/`、
  仓库内 `config/skills/config.toml`、安装目录里的 `.skills-manifest.json` / `.tools-manifest.json`。
  它们按「域」命名（skills / tools），不是 CLI 名；改名只会让用户的技能仓库与安装目录做无谓迁移。
- 不保留旧名兼容：不提供 `skills` 别名、不读 `SKILLS_*` 环境变量、不读
  `~/.config/skills/config.toml`、不读 `~/.cache/skills`；`loadConfig` 里历史的
  `config/skillctl/config.toml` 回退也删掉，只认 `config/skills/config.toml`。
- 不改锁文件 JSON 格式、不改任何命令的语义与 flag、不新增依赖。
- `--only skills|tools` 里的 `skills` 是**域**不是命令名，保持原样。
- 不自动迁移用户技能仓库里的 `tools.lock.d/skills.json` → `tools.lock.d/ces.json`，文档给手改步骤。
- 不改 `docs/design-v2.md` 与 `_research/`（未入库）。

## 3. 方案选择

**A. 一次改完（采用）**：命令名、module、路径、环境变量、发布资产在一个版本里一起换。
**B. 保留 `skills` 别名两步走**：要维护两套命名、两套文档、两套环境变量；用户明确不需要
旧版兼容，放弃。

## 4. 详细改动

### 4.1 命令名与文案

- `main.go` 的 `usageText` 里所有 `skills <子命令>` → `ces <子命令>`；`version` 输出 `ces <version>`。
- 用法/报错/提示里的 `skills xxx` → `ces xxx`：`add.go`、`self.go`、`self_update.go`、`tool.go`、
  `tool_adopt.go`、`tool_rollback.go`、`tool_sync.go`、`init.go`、`sync.go`、`skill_driver.go`、
  `gitops.go`、`sync_only.go`、`main.go`。
- 自更新提示 `已更新 skills %s -> %s` 等 → `ces`。
- `registry.go` 的 `User-Agent`：`skills/<version>` → `ces/<version>`。

### 4.2 发布与安装

- `.github/workflows/release.yml`：产物 `ces-<os>-<arch>`（Windows `.exe`），上传 `dist/ces-*`。
- `install.sh`：`REPO="yujinping/ces"`，下载 `ces-$os-$arch`，安装到 `$BIN_DIR/ces`。
- `Makefile`：`BIN := bin/ces`；`install` 拷到 `$BIN_DIR/ces`；`release` 产出 `dist/ces-<os>-<arch>`。
- `e2e.sh`：`BIN` 默认 `bin/ces`、`WORK` 默认 `/tmp/ces-e2e.XXXXXX`、`CES_CACHE`、
  `$HOME/.config/ces/config.toml`。
- `go.mod`：`module github.com/yujinping/ces`；README 可写 `go install github.com/yujinping/ces@latest`。

### 4.3 自更新

- `selfUpdateRepo = "yujinping/ces"`；`selfUpdateAssetName(goos, goarch)` 返回
  `ces-<os>-<arch>`（Windows 再加 `.exe`）。
- 缓存文件 `$CES_CACHE/self-update.json`（缺省 `os.UserCacheDir()/ces/self-update.json`）。

### 4.4 配置、缓存与状态路径

| 旧 | 新 |
| --- | --- |
| `SKILLS_CONFIG` | `CES_CONFIG` |
| `~/.config/skills/config.toml` | `~/.config/ces/config.toml` |
| `SKILLS_CACHE` | `CES_CACHE` |
| `os.UserCacheDir()/skills` | `os.UserCacheDir()/ces` |
| `$TMPDIR/skills/mirrors`（回退） | `$TMPDIR/ces/mirrors` |
| `SKILLS_GH_API` / `SKILLS_GH_MIRROR` | `CES_GH_API` / `CES_GH_MIRROR` |
| `SKILLS_NO_SELF_UPDATE` | `CES_NO_SELF_UPDATE` |
| `.git/skillctl-pending/` | `.git/ces-pending/` |
| `os.MkdirTemp("", "skills-")` | `os.MkdirTemp("", "ces-")` |
| staging `.skills-new-*` / 备份 `*.skills-old` | `.ces-new-*` / `*.ces-old` |
| `ignoredName` 前缀 `.skills-` | `.ces-` |
| `writableDir` 探测 `.skillctl-write-test-*` | `.ces-write-test-*` |
| `skillsCacheDir()` | `cesCacheDir()` |

### 4.5 工具锁与自登记

- `tool adopt --manager self ces`：`cmdName == "ces"` 时默认 `source.repo = yujinping/ces`、
  `self_update_cmd = "ces self update --version $VERSION"`。
- 文档示例：`tools.lock.d/ces.json`（`id: "ces"`、`install.cmd: "ces"`、
  `source.repo: "yujinping/ces"`、`self_update_cmd: "ces self update --version $VERSION"`）。
- 用户技能仓库一次性迁移：`git mv tools.lock.d/skills.json tools.lock.d/ces.json`，改
  `id` / `install.cmd` / `source.repo` / `self_update_cmd`，再 `ces sync`。

### 4.6 文档

- 更新 `README.md`、`docs/usage.md`、`docs/repo-setup.md`、`docs/registry.md`、`docs/spec-tools.md`
  中的命令名、路径、环境变量、资产名与示例；顺带把 spec-tools 里过时的
  `.skillctl/pending/<id>.json` 更正为 `.git/ces-pending/<id>.json`。
- 历史文档 `docs/spec-stage4.md`、`docs/plan-stage4.md`、`docs/plan-tools.md` 顶部加一行
  「历史文档：v0.4.0 及之前的命令名为 `skills`、仓库名 `skillctl`」，正文不改。
- `main.go` 的 `version = "0.5.0"`。

## 5. 验收

- `gofmt -l .` 空、`go vet ./...`、`go test ./...`、`GOOS=windows GOARCH=amd64 go build`、`./e2e.sh` 全绿。
- `make build` → `bin/ces`；`./bin/ces --version` 输出 `ces 0.5.0`；`./bin/ces help` 里不再出现
  `skills <子命令>`，`skills.lock.d/` / `tools.lock.d/` / `config/skills/config.toml` 保留。
- `HOME=$(mktemp -d) ./bin/ces init --repo …` 写到 `<HOME>/.config/ces/config.toml`。
- 本地 HTTP 假源自更新：资产名 `ces-<os>-<arch>`；`--check` 有更新退出 1、已最新退出 0；
  篡改退出 2 且原二进制不变。
- 仓库改名并推 `v0.5.0` 后：release 资产为 `ces-*` + `checksums.txt` + `install.sh`；
  `sh install.sh` 装出 `~/.local/bin/ces`（`ces 0.5.0`）；`ces self update --check` 退出 0。

## 6. 一次性迁移（发布后）

```bash
# GitHub：skillctl -> ces（旧 URL 自动重定向）
gh repo rename ces --repo yujinping/skillctl
git remote set-url origin https://github.com/yujinping/ces.git

# 本机：搬配置、删旧状态与旧命令，装新命令
mkdir -p ~/.config/ces && mv ~/.config/skills/config.toml ~/.config/ces/config.toml
rm -rf ~/.config/skills ~/.cache/skills
rm ~/.local/bin/skills
sh install.sh                                   # -> ~/.local/bin/ces

# 技能仓库：自身登记改名
git mv tools.lock.d/skills.json tools.lock.d/ces.json   # 再改 §4.5 的 4 个字段
```

技能安装目录（`~/.agents/skills`）与 `.skills-manifest.json` 不动，新 `ces sync` 可照常增量收敛。
