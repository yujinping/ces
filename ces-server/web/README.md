# ces-server 管理后台前端

React + TypeScript + Vite + shadcn 风格组件，打包产物输出到 `ces-server/web/dist/`，由 Go `embed` 内嵌。

## 命令

```bash
pnpm install
pnpm dev                 # 代理 /api 到 http://127.0.0.1:8787
pnpm test -- --run       # Vitest + jsdom + React Testing Library
pnpm build               # tsc --noEmit + vite build，输出 dist/
```

## 认证约定

- 会话 cookie 由服务端设置（HttpOnly），前端请求统一带 `credentials: 'same-origin'`。
- `POST /api/admin/login` 请求体 `{"token":"..."}`，响应体 `{"csrf_token":"..."}`，同时 `Set-Cookie`。
- `GET /api/admin/session` 成功返回 `{"authenticated":true,"csrf_token":"..."}`；未登录返回 401。
- 除 `GET` 外的请求在存在 CSRF token 时发送 `X-CSRF-Token` 头（优先用登录/会话响应体的 `csrf_token`，否则回退读取 `ces_csrf` / `csrf_token` cookie）。
- 任何接口返回 401，前端清除会话状态并跳转 `/login` 显示“会话已过期”。

## 管理 API 合同（前端消费的 JSON 字段）

列表端点需返回对象包装（前端也兼容直接数组）：`{"tools":[]}`、`{"machines":[]}`、`{"tokens":[]}`。

### `POST /api/admin/login` / `GET /api/admin/session` / `POST /api/admin/logout`

```json
{ "authenticated": true, "csrf_token": "..." }
```

`logout` 可返回 204。

### `GET /api/admin/overview`

```json
{
  "machine_count": 4,
  "online_machine_count": 3,
  "drifted_tools": [{ "id": "codex", "name": "codex", "desired_version": "0.177.4", "reason": "..." }],
  "recent_failures": [{ "machine_name": "company-mbp", "tool_name": "codex", "reason": "...", "at": "2026-12-17T09:00:00Z" }],
  "recent_syncs": [{ "id": "run-1", "machine_name": "company-mbp", "started_at": "2026-12-17T08:00:00Z", "status": "ok" }]
}
```

`status` 取值：`ok | failed | partial | blocked | running`。

### 工具

- `GET /api/admin/tools` → `{"tools": ToolSummary[]}`
- `GET /api/admin/tools/{id}` → `ToolDetail`
- `POST /api/admin/tools` → 请求体为编辑后的 `ToolDraft`，响应 `ToolDetail`
- `PATCH /api/admin/tools/{id}` → 请求体 `{"desired_version"?:string,"track"?:"latest"|"pinned","targets"?:string[],"all_machines"?:boolean,"enabled"?:boolean}`，响应 `ToolDetail`
- `POST /api/admin/tools/{id}/asset-choice` → 请求体 `{"platform":"darwin/arm64","url":"..."}`，切换当前期望版本该平台的资产并记住模板，响应 `ToolDetail`
- `DELETE /api/admin/tools/{id}` → 204

`ToolSummary`：

```json
{
  "id": "codex", "name": "codex", "driver": "release|npm|brew",
  "desired_version": "0.177.4", "latest_version": "0.177.5",
  "track": "latest|pinned", "targets": ["company-mbp"], "all_machines": false,
  "last_checked_at": "2026-12-17T08:00:00Z",
  "status": "ok|drift|blocked|error", "status_reason": "...", "enabled": true
}
```

`ToolDetail` 额外包含：

```json
{
  "source": { "kind": "github", "url": "...", "repo": "openai/codex" },
  "install": { "command": "codex", "tag_template": "rust-v$VERSION", "asset_template": "codex-$TRIPLE.tar.gz", "checksum_source": "..." },
  "versions": [{ "version": "0.177.4", "tag": "rust-v0.177.4", "discovered_at": "...", "checksum_ok": true, "desired": true }],
  "assets": [{ "platform": "darwin/arm64", "filename": "...", "url": "...", "sha256": "...", "selected": true }],
  "asset_candidates": [{ "platform": "darwin/arm64", "filename": "...", "url": "...", "sha256": "...", "selected": true, "needs_choice": false }]
}
```

`assets` 是当前期望版本每个平台已选中的资产；`asset_candidates` 是该版本发现到的全部候选。只有自动打分平局、`needs_choice=true` 时，详情页才按该平台提示确认或改选；确认后后端清除标记并记住模板。

### `POST /api/admin/discover`

请求 `{"url":"https://github.com/openai/codex"}`，返回不落库的 `ToolDraft`：

```json
{
  "url": "https://github.com/openai/codex",
  "driver": "release",
  "source": "openai/codex",
  "latest_version": "0.177.4",
  "tag_template": "rust-v$VERSION",
  "asset_template": "codex-$TRIPLE.tar.gz",
  "checksum_source": "GitHub release page sha256 digest",
  "command": "codex",
  "track": "latest",
  "pinned_version": "",
  "all_machines": true,
  "targets": [],
  "warnings": ["..."],
  "asset_ambiguous": false,
  "assets": [
    { "id": "darwin-arm64", "platform": "darwin/arm64", "filename": "...", "url": "...", "sha256": "64位hex", "selected": true },
    { "id": "darwin-arm64-2", "platform": "darwin/arm64", "filename": "...", "url": "...", "sha256": "64位hex", "selected": false }
  ]
}
```

服务端按命令名和平台规则自动为每个平台选中一个资产；新增页不展示候选列表或资产表。`asset_ambiguous` 仅表示自动打分存在平局并已稳定选中一个，不是保存阻塞项。候选随工具版本保存；仅平局时，工具详情页才提示按平台确认或改选。

前端阻断保存的规则（`src/lib/draft.ts`）：

- `driver=release` 时必须有可用资产，且存在被选中的平台资产。
- 选中资产缺少 64 位 sha256 时提示“缺少 sha256 校验值，不能保存”。
- `driver != release` 且 `checksum_source` 为空或 `none` 时同样阻断。

### 机器

- `GET /api/admin/machines` → `{"machines": Machine[]}`

```json
{
  "id": "machine-1", "name": "company-mbp", "hostname": "company-mbp.local",
  "os": "darwin", "arch": "amd64", "client_version": "0.8.0", "group": "office",
  "last_seen_at": "...",
  "last_sync": { "id": "run-1", "machine_name": "company-mbp", "started_at": "...", "status": "failed", "failure_reason": "..." },
  "inventory": [{ "kind": "tool", "id": "codex", "version": "0.177.0", "path": "/usr/local/bin/codex", "managed": true }],
  "drift": [{ "tool_id": "codex", "tool_name": "codex", "desired_version": "0.177.4", "installed_version": "0.177.0", "reason": "..." }]
}
```

### 设备 token

- `GET /api/admin/tokens` → `{"tokens": TokenSummary[]}`
- `POST /api/admin/tokens` → 请求 `{"name"?:string,"group"?:string}`，响应 `{"token": TokenSummary, "secret": "明文只出现这一次"}`
- `DELETE /api/admin/tokens/{id}` → 204

```json
{ "id": "token-1", "name": "company-mbp", "machine_name": "company-mbp", "group": "office", "created_at": "...", "last_used_at": null, "status": "active|revoked" }
```

## 测试

页面行为测试位于 `src/**/*.test.tsx`，通过 `src/api/mock.ts` 注入模块化内存 mock（`createMockApi`），不依赖组件快照。`src/api/client.test.ts` 覆盖真实 HTTP 客户端的 CSRF、cookie 与 401 行为。
