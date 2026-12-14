# 内置常见 MCP 服务商：任务

Status: Draft

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [x] T-01：数据模型与迁移
  - 对应需求：`R-01`、`R-02`、`R-05`、`R-06`、`NFR-04`
  - 改动文件：
    - `backend/migrations/0042_mcp_providers.up.sql` / `.down.sql`：`mcp_providers` 表（含中文注释）、`mcp_connections.provider` 列 + 部分唯一索引、放宽 `mcp_oauth_credentials` 检查约束（`oauth_secret_cipher` 允许 `oauth_issuer=''` 的形态）。
    - `backend/internal/mcp/model.go`（`connection.Provider *int64`、`ConnectionView.Provider *int64`）、`backend/internal/mcp/provider.go`（行模型 `Provider`/`ProviderView`、`LoadProviders`、`resolveProvider`）、对应测试、回滚测试。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/migrate`；`TestSchemaCommentsIntegration`；旧自定义连接回归。

- [x] T-02：内置服务商列表接口
  - 对应需求：`R-01`、`NFR-01`、`NFR-02`、`NFR-05`
  - 改动文件：`backend/internal/mcp/service.go` + `handler.go`（`GET /mcp/providers`，每次读表、动态计算 `configured`、按 `sort_order,id` 排序）、`backend/internal/router/router.go`（路由）、`provider_test.go`。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/router`；未配置/已配置/已停用、无敏感字段、改库后立即反映、MCP 未启用返回 `MCP_DISABLED`。

- [x] T-03：运维命令 `cmd/mcp-provider`
  - 对应需求：`R-07`、`R-10`、`NFR-01`、`NFR-02`
  - 改动文件：`backend/cmd/mcp-provider/main.go`、`backend/internal/providercli/`（`list`/`set`/`enable`/`disable`/`delete(rm)`、AAD 加解密、端点 HTTPS 校验、被连接引用时 `RESTRICT` 拒绝）、`providercli_test.go`、`backend/.env.example` + `README.md` 的运维说明。
  - 验收方式：`go build ./... && go test -race -count=1 ./internal/providercli`；字段校验、加密往返、列表不回显明文、FIFO 迁移可用、非 HTTPS 拒绝。

- [x] T-04：一键连接与固定端点 OAuth（pinned 流程）
  - 对应需求：`R-02`、`R-03`、`R-05`（后端校验）、`R-08`、`NFR-03`
  - 改动文件：`backend/internal/mcp/service.go`（create-or-reuse）、`oauth.go`（pinned Provider 构造与 `iss` 策略：`require_issuer=false` 时缺 `iss` 放行、出现则必须匹配）、`oauth_handler.go`（回调重定向）、`handler.go`（connect 接口）、`router.go`、对应测试。
  - 验收方式：`go test -race -count=1 ./internal/mcp`；首次/复用/并发/停用/iss 缺失与不匹配分支、client secret 按连接 AAD 重新加密、重新授权失败保留原连接、禁止修改固定配置、回调只标记本次授权的连接、授权后刷新与启用。

- [x] T-05：前端内置服务表格与授权收口
  - 对应需求：`R-02`、`R-03`、`R-04`、`R-05`、`R-09`
  - 改动文件：`frontend/src/api/mcp.ts`、`frontend/src/api/types.ts`、`frontend/src/pages/settings/mcp-connections.tsx`（内置服务表格、connect、回调自动刷新+启用、provider 连接编辑限制）、`mcp-connection-dialog.tsx`、对应测试。
  - 验收方式：`npm run lint && npx tsc --noEmit && npx vitest run src/pages/test`；覆盖表格语义与三列、已配置/未配置/停用、连接跳转、已连接状态由 `provider` 关联得出、「管理」定位、回调收口成功与失败、编辑限制、自定义连接回归。

- [x] T-05a：内置服务卡片化与连接去重
  - 对应需求：`R-09`
  - 改动文件：`frontend/src/pages/settings/mcp-providers.tsx`（表格改为响应式卡片网格，卡片内展示授权/启用状态、重新授权、测试并刷新、管理与启用开关）、`frontend/src/pages/settings/mcp-connections.tsx`（自定义连接列表默认过滤内置连接，`mcp_manage` 按需展开）、`frontend/src/pages/settings/mcp-page.tsx`、对应测试。
  - 验收方式：`npm run lint && npm run build && npm run test`；覆盖卡片语义、未配置/可连接/待授权/已授权、内置连接默认不出现在自定义列表、管理展开与收起、回调成功/失败、编辑限制、自定义连接回归。

- [ ] T-06：文档与全量门禁
  - 对应需求：`R-01`～`R-10` 的交付说明
  - 改动文件：`README.md`（`cmd/mcp-provider` 用法、服务商获取凭据与回调地址）、`docs/architecture.md`、`docs/history.md`、`.env.example` 说明（服务商凭据不再走环境变量）；spec 归档。
  - 验收方式：`go build ./... && go vet ./... && go test -race -count=1 ./...`；`cd frontend && npm run lint && npx tsc --noEmit && npx vitest run && npm run build`。集成测试无 `MINDOS_TEST_DSN` 时如实记录跳过。