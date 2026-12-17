# ces

ces 由两个组件组成：

- **ces-cli**：轻量同步 agent。配置服务端地址和设备 token，执行 `ces sync` 把本机工具收敛到服务端期望状态。
- **ces-server**：控制面和管理后台。管理工具与版本、自动检查上游发布、绑定机器、记录漂移和同步结果。

客户端不再读取 Git 仓库，不维护 `tools.lock.d/` 或 `skills.lock.d/`，也不提供工具发布和回滚命令。版本登记、自动升级目标、回滚策略全部由服务端决定；客户端只负责本机探测、安全安装和回报。

## 构建

需要 Go 1.26 和 pnpm：

```bash
make build          # bin/ces、bin/ces-server，并先构建嵌入的管理后台
make test           # Go 测试
make test-web       # Vitest + jsdom 页面功能测试
make check          # vet + Go 测试 + 页面测试
```

安装到 `/usr/local/bin`：

```bash
make install-cli
make install-server
```

默认安装路径为 `/usr/local/bin`，可通过 `BIN_DIR` 覆盖。

## 启动服务端

首次初始化会创建 SQLite 数据库和权限为 `0600` 的管理员 token 文件，token 只保存哈希：

```bash
bin/ces-server init --db ~/.local/state/ces-server/ces.db \
  --admin-token-file ~/.config/ces-server/admin.token

bin/ces-server serve --addr 127.0.0.1:8080 \
  --db ~/.local/state/ces-server/ces.db \
  --admin-token-file ~/.config/ces-server/admin.token
```

默认监听回环地址；对外提供时配置 HTTPS 反向代理。管理后台由 Go `embed` 内嵌在二进制中，运行时不依赖 Node.js。

服务端使用 SQLite 作为唯一数据库，启用 WAL、外键和版本化 migration。v1 目标是单机单进程部署，不引入 PostgreSQL、Redis 或独立任务队列。

服务端 discover 访问 GitHub、npm、Homebrew 时遵循进程环境变量 `HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`（标准 Go 语义，支持 `http://`、`https://`、`socks5://` 代理）。服务器所在网络不能直连 GitHub 时，例如：

```bash
HTTPS_PROXY=http://127.0.0.1:7897 bin/ces-server serve --addr 127.0.0.1:8080 \
  --db ~/.local/state/ces-server/ces.db \
  --admin-token-file ~/.config/ces-server/admin.token
```

代理只改变出站连接路径，不放松 discover 的 SSRF 校验：目标域名仍须在服务端解析为公网地址（Clash fake-ip 返回的 `198.18.0.0/15` 会被拒绝，需把域名加入 `fake-ip-filter` 或使用真实 DNS）。

## 配置客户端

配置文件位于 `~/.config/ces/config.toml`：

```toml
[server]
url = "https://ces.example.com"
token = "ces_dev_xxxxxxxx"

[machine]
name = "company-mbp"
```

`server.url` 和 `server.token` 必填，`machine.name` 可选。也可以直接初始化：

```bash
ces init --server https://ces.example.com --token ces_dev_xxxxxxxx
ces sync --dry-run --json
ces sync
ces version
```

首次同步后，设备 token 绑定到由服务端分配的机器；客户端提交的 `install_id` 发生变化时会得到冲突错误，需要管理员吊销旧 token 并重新签发。

## 同步语义

1. 每次 `sync` 都联系服务端获取本次 `state_id` 和完整期望状态；断网或响应非法时直接失败，不使用缓存期望状态。
2. `--dry-run` 只展示计划和 JSON 结果，不下载制品、不安装、不写 install ID/状态、不回报。
3. 工具逐项执行，一项失败或 blocked 不会阻断其他项，整体最终返回非零。
4. 客户端只接受固定驱动和结构化参数：`release`、`npm`、`brew`、`self`，不执行服务端下发的 shell 字符串。
5. 下载资产必须提供 sha256；先写临时文件并校验，成功后原子替换，验证失败时恢复旧文件。
6. 目标目录不可写、文件属于其他包管理器、需要 sudo 或不属于当前用户时返回 blocked；任何情况下都不会自动提权。
7. 服务端返回 `client_update` 时，客户端先校验并原子更新自身，再由新二进制继续本次同步；没有独立的自更新命令。

本地配置、state、cache 和 manifest 只记录本机事实及恢复信息，不是期望状态的权威来源。

## 文档

- 客户端详细用法：`docs/usage.md`
- CLI 设计：`docs/superpowers/spec/20261217-cli-sync-agent.md`
- 服务端设计：`docs/superpowers/spec/20261217-server-control-plane.md`
- 实现计划：`docs/superpowers/plans/`

旧版以 Git 仓库为权威的说明保留在 `docs/spec-repository.md`、`docs/spec-tools.md` 等历史文档中，仅用于迁移参考，不代表当前运行模式。
