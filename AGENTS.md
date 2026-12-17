# Repository Instructions

## 开发流程

- 采用 SDD（Spec-Driven Development）：任何功能、架构或跨模块改动，先用 superpowers brainstorming 确认设计，再写 spec；用户批准后才能写实现计划并修改代码。
- 采用 TDD（Test-Driven Development）：先写失败测试，再做最小实现使测试通过，最后重构；禁止先实现后补测试。
- 服务端管理页面必须写 Vitest + jsdom 页面功能测试，覆盖新增/编辑/确认/取消/错误/空状态；不得用组件快照或 Go API 测试替代，后端 API 仍须有 Go 测试。
- spec 放在 `docs/superpowers/spec/`，命名：
  - CLI：`yyyymmdd-cli-<topic>.md`
  - server：`yyyymmdd-server-<topic>.md`
- 日期为 spec 开始当天，例如 `20261217-server-control-plane.md`。
- 跨 CLI/server 的设计拆成两份 spec 并互相链接。
- 实现计划放在 `docs/superpowers/plans/`，spec 批准后再写。

## 提交与推送

- 本地 commit 不需要运行门禁或测试。
- push 前必须运行全部测试并全部通过；任何测试失败都禁止 push。

## 目录与技术栈

- `ces-cli/`：`ces` 客户端 Go 源码。
- `ces-server/`：`ces-server` Go 源码。
- `ces-server/web/`：React + TypeScript + Vite + shadcn/ui；`pnpm` 管理依赖，Vitest + jsdom 测试。
- 服务端用 Go `embed` 内嵌 `ces-server/web/dist`，运行时不依赖 Node.js。
- 根目录保留一个 Go module；`ces-cli` 与 `ces-server` 是两个独立 main package；共享协议 DTO 放在 `internal/protocol/`。
