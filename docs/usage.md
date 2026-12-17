# ces CLI 使用说明

`ces` 是 `ces-server` 的本机同步 agent。它只保留 `init`、`sync` 和 `version`。

## 安装与版本

```bash
make build
make install-cli
ces version
```

旧版的 `add`、`update`、`tool adopt/upgrade/rollback/status`、`self update`、`--root`、`--repository` 和 `--ref` 不再存在。工具登记、版本选择和回滚都在服务端管理后台完成。

## 配置

默认配置文件是 `~/.config/ces/config.toml`（设置了 `XDG_CONFIG_HOME` 时为其下的 `ces/config.toml`）。最小配置如下：

```toml
[server]
url = "https://ces.example.com"
token = "ces_dev_xxxxxxxx"

[machine]
name = "company-mbp"
```

可用 `ces init` 创建：

```bash
ces init --server https://ces.example.com --token ces_dev_xxxxxxxx
ces init --server https://ces.example.com --token ces_dev_xxxxxxxx --machine company-mbp
```

配置已存在时 `init` 拒绝覆盖；确需替换时加 `--force`。文件权限为 `0600`，命令不会回显 token。`init` 不访问网络，第一次 `sync` 才绑定设备 token 和机器。

可选的本机覆盖项只有绝对路径：

```toml
[tools]
dir = "/usr/local/bin"

[install]
dir = "/usr/local/share/ces"
```

旧配置中的 `[repository]`、`[workspace]` 等键会被拒绝，避免把 Git 模式和新同步模式混用。

## sync

```bash
ces sync
ces sync --dry-run
ces sync --dry-run --json
ces sync --json
```

一次 `sync` 的行为：

1. 读取最小配置和稳定的本机 `install_id`，取得进程内互斥锁。
2. 把上次已探测的 inventory 提交给 `POST /api/v1/sync`，取得本次 `state_id` 与完整的工具期望状态。
3. 若服务端返回 `client_update`，先校验 sha256、原子替换当前二进制，再 `exec` 新二进制继续同一轮同步。
4. 对本机命令重新探测版本和真实路径，对每个期望项执行 skip、安装、升级、降级或 blocked。
5. 通过 `POST /api/v1/sync/report` 回报每个结果；部分失败不会阻止其他工具执行或回报。

服务端不可达、响应格式非法、协议版本不支持或缺少 `state_id` 时，同步直接失败。本地缓存只保存按 sha256 命名的已校验制品，不保存可以替代服务端响应的期望状态。

`--dry-run` 会联系服务端取得只读计划，但不下载制品、不调用安装 driver、不创建安装目录、不写 install ID/摘要/恢复信息，也不发送 report。`--dry-run` 的响应不需要 `state_id`。

退出码：

- `0`：所有项一致或成功；
- `1`：存在失败、blocked、报告失败、服务端拒绝或并发锁冲突；
- `2`：参数或配置错误。

## 安装与安全

客户端只实现服务端下发的固定 driver：

- `release`：下载单个二进制或可安全解包的单文件归档，校验 sha256，在目标目录写临时文件后原子替换；
- `npm`：调用本机 npm 安装精确版本，不直接修改 `node_modules`；
- `brew`：只按服务端明确给出的 formula/version 探测或执行，不猜 formula；
- `self`：只执行服务端给出的结构化 argv 模板，不经过 shell。

所有命令都以 argv 执行，不执行 shell 字符串，也不自动 `sudo`。缺少 sha256、摘要不符、归档含路径穿越/软链/多文件、目标目录不可写、真实路径位于其他包管理器受管目录或当前用户无所有权时，客户端拒绝替换并回报失败或 blocked。安装后验证失败时恢复本次替换前的文件。

`release` v1 不支持通用多文件 package 布局。卸载工具也不是客户端能力；服务端取消目标后，客户端只停止管理，不删除已有文件。

## 本地目录

- 配置：`~/.config/ces/config.toml` 或 `$XDG_CONFIG_HOME/ces/config.toml`；
- 缓存：`$CES_CACHE`，否则 `~/.cache/ces` 或 `$XDG_CACHE_HOME/ces`；
- 状态：`$CES_STATE`，否则 `~/.local/state/ces` 或 `$XDG_STATE_HOME/ces`。

状态目录包含 `install_id`、`summary.json`、`manifest.json` 和短生命周期的失败恢复信息。manifest 只记录由 ces 实际安装的文件。并发互斥通过配置目录的文件描述符锁完成，不创建持久化 lock 文件，因此 dry-run 不产生本地状态。

v1 在 macOS 和 Linux 上实现原子替换与并发锁；Windows 构建会在拿锁阶段明确拒绝同步，不会在缺少并发保护时继续安装。
