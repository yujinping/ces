# ces-server 控制面实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现一个单二进制、SQLite 持久化、内嵌 React 管理后台的同步控制面，完成工具登记、版本发现、机器绑定、期望状态与同步回报闭环。

**Architecture:** Go HTTP 服务按 API、存储、discover、scheduler 分层；SQLite 是唯一权威状态，事务写状态和审计；制品只保存 URL 与 sha256。设备 API 和管理 API 使用不同认证。React 页面只通过 JSON API 工作，`embed` 进 Go 二进制。

**Tech Stack:** Go 1.26、`modernc.org/sqlite`、标准库 `net/http`、`embed`；React、TypeScript、Vite、shadcn 风格组件、pnpm、Vitest + jsdom + React Testing Library。

**Spec:** `docs/superpowers/spec/20261217-server-control-plane.md`

**Global Constraints:**

- 先写失败测试，再最小实现；页面行为只用 Vitest + jsdom 验证，后端另写 Go 测试。
- 使用共享 `internal/protocol`，不得复制 DTO。所有自动提升必须检查版本、平台资产、sha256 和结构化安装描述。
- token 只存哈希；日志、错误和 API 列表不得返回完整 token。discover 拒绝 loopback、私网、元数据地址与跨主机不安全重定向。
- SQLite migration 版本化执行；机器、期望状态、同步结果和审计在同一事务边界内更新。v1 不支持多实例。
- 不自动 sudo，不执行服务端下发脚本；安装状态用结构化字段表达。
- 管理操作先返回草稿，确认后才保存；目标移除后客户端停止管理但不卸载。

**Review Focus:** token 绑定竞态、state_id 与机器归属、重复 report 幂等、缺 sha256 不提升、SSRF 重定向检查、scheduler 与手动修改竞态、页面确认/取消与 401 流程。

## 任务 1：协议、配置与入口

**Files:** `ces-server/main.go`、`ces-server/internal/config/*`、`ces-server/internal/httpapi/server.go`、对应测试。

**Interfaces:** `Run(ctx, Config, Dependencies) error`；配置含监听地址、SQLite 路径、管理员 token、公开 URL、检查间隔；实现 `ces-server init` 生成管理员 token，其他启动提供 HTTP 服务。

- [ ] 测试缺配置、非法地址、非 0600 token 文件、已有数据库 migration 版本和重复 init；实现配置、入口与 `/healthz`。

## 任务 2：SQLite migration 与领域仓储

**Files:** `ces-server/internal/store/*_test.go` 先写，再写 migration 与 store。

**Interfaces:** `Open(ctx, path) (*Store, error)`；migration 覆盖 machines、tokens、groups、tools、targets、versions、states、sync_runs、results、audit、client_channel；对外操作均接收 `context.Context`。

- [ ] 测试 WAL/foreign_keys、事务回滚、token 只存哈希、state 与结果关联、重复 report 幂等；实现最小 migration 和仓储。

## 任务 3：设备同步 API

**Files:** `ces-server/internal/httpapi/device.go` 与测试。

**Interfaces:** `POST /api/v1/sync`、`POST /api/v1/sync/report`；bearer device token；首次绑定 machine，install_id 变化返回 409，吊销返回 401。

- [ ] 测试 dry-run 不注册机器且无 state_id、平台资产缺失返回 blocked、正常请求固定 state、report 只能由所属机器提交、部分失败不改期望版本；实现 API。

## 任务 4：结构化安装描述与版本决策

**Files:** `ces-server/internal/catalog/*` 与测试。

**Interfaces:** `BuildTarget(ToolVersion, Platform) (protocol.ToolTarget, error)`；`PromoteLatest` 只在四个条件全部满足时更新期望版本，手动版本/回滚转 pinned 并写审计。

- [ ] 测试缺 sha256、非法 driver、无平台资产均不提升；latest 正常提升；pinned 不自动变化；禁用/移除目标生成“停止管理”状态；实现并接事务。

## 任务 5：安全 discover 与远端描述

**Files:** `ces-server/internal/discover/*`、HTTP provider 与测试。

**Interfaces:** `Discover(ctx, url) (Draft, error)`；草稿可编辑、不落库；HTTP client 每次 DNS 与 redirect 后检查地址。

- [ ] 测试 GitHub release 识别、npm/brew/直接 URL 候选、缺校验值警告、候选歧义、loopback/私网/metadata、非法 redirect、超时与响应大小；实现 provider 和确认保存。

## 任务 6：管理 API、认证与审计

**Files:** `ces-server/internal/httpapi/admin.go`、auth/session 与测试。

- [ ] 测试管理员登录设置 HttpOnly cookie 和 CSRF、401/过期、工具草稿确认后落库、取消不落库、版本固定/回滚转 pinned、token 仅创建时显示一次、吊销、机器 inventory/drift；所有写操作有 audit。

## 任务 7：进程内 scheduler

**Files:** `ces-server/internal/scheduler/*` 与测试。

- [ ] 用可控 clock/checker 测试周期检查、超时扫描、同一工具不并发、失败不提升且保留旧期望、停止时等待运行中任务退出；实现 ticker 与数据库状态，不引入队列服务。

## 任务 8：React 管理后台与页面功能测试

**Files:** `ces-server/web/package.json`、Vite/TS 配置、`src/**`、`src/**/*.test.tsx`。

- [ ] 先写 React Testing Library + jsdom 测试，覆盖新增工具 loading/草稿/编辑/取消/确认、缺校验值和歧义、详情固定/回滚和目标确认、创建 token 一次显示、吊销确认、机器漂移、401/错误/空状态。
- [ ] 写页面实现并保证请求均指向 JSON API；用 shadcn 风格基础组件，不依赖快照。运行 `pnpm test -- --run` 与 `pnpm build`，把 dist 嵌入 Go。

## 任务 9：部署、文档与整体验证

- [ ] Go `embed` 使用 `all:web/dist`；构建脚本先 pnpm build 再 go build；示例配置只含必要项。端到端测试用真实 Go server + SQLite migration + 临时 httptest 上游，验证登记、发现、sync、report、回滚。
- [ ] 运行 `go test ./...`、`pnpm test -- --run`、`pnpm build` 和 `go build ./ces-server`；逐条映射 spec 验收，不提交测试产物。

## 任务 10：token 创建后一键复制

**Files:** `ces-server/web/src/lib/clipboard.ts`、`ces-server/web/src/pages/TokensPage.tsx`、`ces-server/web/src/pages/TokensPage.test.tsx`。

**Interfaces:** `copyText(text: string): Promise<boolean>`；新 token 提示条提供 `复制 token` 按钮，成功显示 `已复制`，失败显示 `复制失败，请手动选择复制`。

- [x] 先写页面测试：一键复制写入完整明文并反馈 `已复制`；剪贴板 API 拒绝时回退 `document.execCommand('copy')`；回退也失败时显示失败提示；重新创建或点「我已保存」后重置复制状态。
- [x] 实现 `copyText` 和按钮，运行 `pnpm test -- --run`、`pnpm build`。

## 任务 11：discover 出站代理支持

**Files:** `ces-server/internal/discover/fetch.go`、`ces-server/internal/discover/discover.go`、`ces-server/internal/discover/proxy_test.go`。

**Interfaces:** `HTTPFetcher.Proxy func(*url.URL) (*url.URL, error)`；`discover.New` 默认从 `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` 构造代理选择函数；`HTTPFetcher` 实现 `http.RoundTripper`，按请求选择直连 transport 或代理 transport。

- [x] 先写测试：`HTTPS_PROXY`/`NO_PROXY` 选择；请求经 httptest 代理发出；代理模式下内网/loopback/元数据目标仍返回 `ErrBlockedURL` 且代理零命中；代理下重定向到内网被拒；非法代理配置返回明确错误。
- [x] 实现直连/代理 transport 分流（直连保留 SSRF 防护拨号器，代理 transport 用普通拨号器连接可信代理），更新文档并运行 `go test ./...`、`make build`。

## 任务 12：平台资产自动选择，登记流程去掉人工选资产

**Files:** `ces-server/internal/discover/pattern.go`、`github.go`、`types.go`、`catalog/types.go`、`store/migrations/0002_*.sql`、`store/tools.go`、`httpapi/admin.go`、`web/src/pages/NewToolPage.tsx`、`ToolDetailPage.tsx` 及对应测试。

**Interfaces:** `catalogueAssets(assets, command, version, prefs)` 每平台返回排序后的候选与选中的资产；`catalog.InstallDesc.AssetPreferences map[string]string`；`tool_versions.candidates_json` 存候选；`POST /api/admin/tools/{id}/asset-choice` 按平台改选并记住模板。

- [x] 先写测试：codex 风格资产按命令名自动选中 `codex-*` 主程序；同等候选给警告但不阻断；`AssetPreferences` 模板优先于自动打分；新工具页不渲染候选/资产表且可保存；工具详情按平台改选资产并调用 API；store 持久化候选与选择。
- [x] 实现打分、候选存储、改选 API 与页面，更新文档并运行 `go test ./...`、`pnpm test -- --run`、`pnpm build`、`make build`。
