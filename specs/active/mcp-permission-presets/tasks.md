# MCP 权限快捷键：任务

Status: Draft

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [x] T-01：新增 `trusted_all` 策略与直接执行路径
  - 对应需求：`R-05`、`R-06`、`NFR-03`、`NFR-04`
  - 改动文件：
    - `backend/migrations/0044_mcp_tool_trusted_all.up.sql` / `.down.sql`：放宽 `mcp_tools.policy` CHECK、更新中文注释、回滚降级。
    - `backend/internal/mcp/model.go`：新增 `PolicyTrustedAll`。
    - `backend/internal/mcp/binding.go`：`authorized()` 接受 `trusted_all`。
    - `backend/internal/mcp/refresh.go`：`SetPolicy` 允许受支持工具设置 `trusted_all`。
    - `backend/internal/agent/external_tools.go`：新增 `ExternalTrustedAll`，与 `trusted_read` 共用直接调用装配。
    - `backend/internal/mcp/integration_test.go`、`invoke_test.go`、`backend/internal/agent/external_tools_test.go` 及新增迁移测试。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/agent ./internal/migrate`；覆盖写工具可设、unsupported 拒绝、绑定冲突、直接调用无提案、审计存在、迁移正反向及 `TestSchemaCommentsIntegration`。

- [x] T-02：连接权限投影与批量预设接口
  - 对应需求：`R-01`～`R-04`、`R-07`、`R-08`、`NFR-01`、`NFR-02`、`NFR-05`
  - 改动文件：
    - `backend/internal/mcp/model.go`：`Permission` 类型、`ConnectionView.Permission`、`connection.view` 派生规则。
    - `backend/internal/mcp/service.go` 或新文件 `permission.go`：`SetPermission` 事务、模式校验、受支持工具筛选、版本更新。
    - `backend/internal/mcp/handler.go`：`SetPermission` Handler 与错误映射；`backend/internal/router/router.go` 新增 `PUT /mcp/connections/:id/permission`。
    - `backend/internal/mcp/*_test.go`：三种模式、custom/unset 派生、幂等、跨账号、无工具、并发与原子性。
  - 验收方式：`go test -race -count=1 ./internal/mcp ./internal/router`；断言每种模式的策略/版本、unsupported 保持 disabled、重复请求不增版本、失败回滚、响应 `permission` 正确。

- [x] T-03：前端权限快捷键与高风险提示
  - 对应需求：`R-08`～`R-10`
  - 改动文件：
    - `frontend/src/api/types.ts`：`MCPPolicy` 增加 `trusted_all`，新增 `MCPPermissionMode` 与 `MCPConnection.permission`。
    - `frontend/src/api/mcp.ts`：`setMCPPermission`。
    - `frontend/src/pages/settings/mcp-connections.tsx`：连接行权限选择、`all` 确认弹框、高风险 Toast/提示、逐工具 `trusted_all` 选项与确认、无工具禁用。
    - `frontend/src/pages/settings/mcp-providers.tsx`（如需）：已授权内置连接显示当前权限摘要，实际修改仍走连接行。
    - `frontend/src/pages/settings/test/mcp-providers.test.tsx`、`frontend/src/pages/test/settings.test.tsx` 或新增设置页测试。
  - 验收方式：`cd frontend && npm run lint && npm run build && npm run test`；覆盖三档选项与说明、`custom/unset` 回显、`all` 取消不发请求、确认后请求参数、成功 Toast、逐工具 `trusted_all`、unsupported 无下拉、内置连接管理展开后可用。

- [ ] T-04：文档与全量门禁
  - 对应需求：`R-01`～`R-11` 的交付说明，`NFR-04`
  - 改动文件：`README.md`（MCP 权限说明）、`docs/architecture.md`（策略枚举与直接执行边界）、`docs/history.md`（取舍与风险）、必要时更新 `specs/active/mcp-builtin-providers/design.md` 的交叉引用；完成后归档本 spec。
  - 验收方式：`go build ./... && go vet ./... && go test -race -count=1 ./...`；`cd frontend && npm run lint && npm run build && npm run test`；集成测试无 `MINDOS_TEST_DSN` 时如实记录跳过。
