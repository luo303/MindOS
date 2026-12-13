# 内置常见 MCP 服务商：任务

Status: Draft

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [ ] T-01：数据模型
  - 对应需求：`R-02`、`R-05`、`R-06`、`NFR-04`
  - 改动文件：`backend/migrations/`（下一个空号：`mcp_connections.provider` 列、部分唯一索引与中文注释）、`backend/internal/mcp/model.go`、`service.go` 的连接查询与视图、对应测试。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/migrate`；`TestSchemaCommentsIntegration`；旧自定义连接回归。
- [ ] T-02：配置与内置注册表
  - 对应需求：`R-01`、`R-03`、`R-07`、`NFR-01`、`NFR-02`
  - 改动文件：`backend/internal/mcp/providers.go`（静态定义与凭据合并）、`backend/internal/config/config.go`（`MCPConfig.Providers`）、`backend/cmd/server`（装配注入）、`backend/internal/mcp/handler.go` + `router.go`（`GET /mcp/providers`）、`.env.example`。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/config`；未配置/配置齐全、无敏感字段、非 HTTPS 拒绝。
- [ ] T-03：一键连接与固定端点 OAuth
  - 对应需求：`R-02`、`R-03`、`R-08`、`NFR-03`
  - 改动文件：`backend/internal/mcp/service.go`（create-or-reuse）、`oauth.go`（pinned 流程与 `iss` 策略）、`oauth_handler.go`（回调重定向目标）、`handler.go`（connect 接口）、`router.go`、对应测试。
  - 验收方式：`go test -race -count=1 ./internal/mcp`；首次/复用/并发/未配置/iss 缺失与不匹配分支。
- [ ] T-04：前端内置服务表格与授权收口
  - 对应需求：`R-02`、`R-03`、`R-04`、`R-05`、`R-09`
  - 改动文件：`frontend/src/api/mcp.ts`、`frontend/src/api/types.ts`、`frontend/src/pages/settings/mcp-connections.tsx`（内置服务表格、connect、回调自动刷新+启用、provider 连接编辑限制）、`mcp-connection-dialog.tsx`、对应测试。
  - 验收方式：`npx vitest run src/pages/test`；覆盖表格语义与三列、已配置/未配置、连接跳转、已连接状态由 `provider` 关联得出、「管理」定位、回调收口成功与失败、编辑限制、自定义连接回归。
- [ ] T-05：文档与全量门禁
  - 对应需求：`R-01`～`R-08` 的交付说明
  - 改动文件：`backend/.env.example`（各服务商凭据注释与获取入口）、`README.md`（环境变量表）、`docs/architecture.md`、`docs/history.md`。
  - 验收方式：`go build ./... && go vet ./... && go test -race -count=1 ./...`；`cd frontend && npm run lint && npx tsc --noEmit && npx vitest run && npm run build`。集成测试无 `MINDOS_TEST_DSN` 时如实记录跳过。
