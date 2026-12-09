# Lore 外接 MCP 工具：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。本期不接内置联网搜索。规格获项目所有者审核后，再按顺序一次实现一个任务；先补可复现测试，目标门禁通过后才能勾选。

- [x] T-01：封装受限 Streamable HTTP 客户端，验证协议和出站边界。
  - 对应需求：`R-01`、`NFR-02`、`NFR-04`。
  - 改动范围：`backend/internal/platform/mcp/`、`backend/go.mod`、`backend/go.sum`。
  - 验收：`go test -race -count=1 ./internal/platform/mcp`；用 TLS 假服务验证 Bearer、分页、JSON/SSE 返回、取消、会话关闭、无自动重发，覆盖受控 DNS、内网地址拒绝、重定向和响应上限；记录已核实的 SDK 版本。
  - 实现顺序：先写传输契约和网络边界测试；再实现端点规范化、受限 HTTP 传输及会话初始化、列表、调用和关闭；最后运行本任务门禁，不修改 Agent、设置路由或数据库。
  - 验证记录：官方 Go MCP SDK `v1.9.0`；本机 TLS 假服务覆盖分页目录完整性、JSON/SSE、拒绝续调与反向调用、网络和响应边界。后端 `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...` 通过；未配置 `MINDOS_TEST_DSN`，真库集成用例跳过。未发送真实 MCP 请求，百炼冒烟留至 T-05。

- [x] T-02：实现账号隔离的连接、刷新和逐工具授权 API。
  - 对应需求：`R-01`、`R-02`、`NFR-01`、`NFR-04`。
  - 改动范围：`backend/internal/mcp/`、成对 SQL 迁移、`backend/internal/config/`、`backend/internal/router/router.go`、`backend/cmd/server/`、`backend/.env.example`。
  - 验收：`go test -race -count=1 ./internal/mcp ./internal/config ./internal/router`；用 `MINDOS_TEST_DSN` 在独立 PostgreSQL 测试库验证配对迁移、跨账号查询、密文绑定、目录失败不覆盖、定义变更及并发更新。未启用的部署不允许连接管理触发网络。
  - 验证记录：独立 PostgreSQL 16 + pgvector 上通过上述竞态测试和 0034 回退重升，未连接应用数据库。

- [x] T-03：在会话轮次动态装配已授权工具，先验证可信读路径。
  - 对应需求：`R-02`、`R-03`、`R-05`、`R-07`、`NFR-03`、`NFR-04`。
  - 改动范围：`backend/internal/agent/`、`backend/internal/chat/`、`backend/internal/mcp/`、`backend/cmd/server/`。
  - 验收：`go test -race -count=1 ./internal/agent ./internal/chat ./internal/mcp`；用假模型选择对应 Schema 工具，核对仅外发允许的参数、轮次预算、记忆提炼跳过、授权撤销、运行中定义变更和未选 MCP 的行为回归。此任务完毕仍不对模型开放未实现安全执行的远程写工具。
  - 验证记录：上述竞态测试与服务装配测试在临时 PostgreSQL 环境通过；假 MCP 服务确认目录变化时零调用、调用仅携带工具参数、预检对象不能重复调用。

- [x] T-04：复用审批批次，增加 MCP 写回执和故障恢复。
  - 对应需求：`R-04`、`R-05`、`R-06`、`R-07`、`NFR-01`、`NFR-04`。
  - 改动范围：`backend/internal/agent/runtime*.go`、`backend/internal/agent/resume_context.go`、`backend/internal/chat/batch_*.go`、`backend/internal/approval/`、会话关闭路径、成对 SQL 迁移。
  - 验收：配置 `MINDOS_TEST_DSN` 后运行 `go test -race -count=1 ./internal/agent ./internal/approval ./internal/chat`；验证混合批次、拒绝、部分完成、旧断点、配置撤销、各故障窗口、代次切换、重复提交和历史结果。用假远端统计 `tools/call` 与副作用次数，确认结果未知不被记为未执行或重复发送。
  - 验证记录：临时 PostgreSQL 16 + pgvector 上通过全量后端竞态测试和成对迁移。新增用例覆盖同批待办与远程写、拒绝、跨恢复代次的回执、精确参数、重复提交、原执行请求标识和结果未知投影；暂未用真实外部写服务执行操作。

- [x] T-05：完成设置、聊天选择与审批 UI，验证端到端并更新文档。
  - 对应需求：`R-01`–`R-07`、`NFR-01`–`NFR-04`。
  - 改动范围：`frontend/src/api/`、`frontend/src/pages/settings/`、`frontend/src/pages/chat/`，测试放各自 `test/`；`README.md`、`docs/architecture.md`、`docs/history.md`。
  - 验收：前端运行 `npm run lint`、`npm run test`、`npm run build`；后端运行 `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...`（含真库环境）。在已批准的真实 MCP 测试服务验证设置→选择→读取，以及批准、拒绝、重进和结果未知的界面流程。记录任何跳过项和原因，验收后按仓库约定归档。
  - 自动化与此前验证记录：前后端自动化门禁、临时 PostgreSQL 和本地假模型/MCP 测试已通过；真实百炼调用未运行（本地未注入轮换后的令牌），浏览器 CDP 握手超时。未动应用库，无百炼额度消耗。
  - 协议兼容跟进：部署者实测百炼初始化报出 `2024-11-05`。本地 TLS 假服务验证该版本能在同一 HTTP 端点完成初始化与工具发现，且不启用独立 SSE 或自动续调；当时尚未复测变更后的真实百炼工具发现。
  - 验收记录：项目所有者确认 T-05 验收完成，同意归档。

- [x] T-06：设置启用后自动用于聊天，移除每轮装配数量上限。
  - 验收：连续轮次和不同会话自动使用账号授权工具，关闭立即影响新轮次。覆盖超过三个连接和十六个工具时的完整装配、账号隔离、无授权时的内置回答、旧请求、`/ask`、记忆提炼、写审批与撤销。用假模型和 MCP 服务验证模型按需调用及真实发包边界。通过前后端门禁后更新 README 和架构文档。
  - 验证记录：独立 PostgreSQL 16 上通过后端构建、vet 和全量竞态测试。验证四个连接的二十个授权工具全部装配、跨账号隔离、停用连接、连续消息、不同会话、读调用与本地审批恢复的记忆资格。前端 lint、116 项测试和生产构建通过。Chrome 调试端点不可用，未接真实百炼执行工具调用。
  - 后续修正：已完成轮次只从用户原文提炼记忆。超长工具结果保留有界前缀，完整响应先经过凭据检查。后端重新通过构建、vet 和含独立 PostgreSQL 的全量竞态测试。已保存的百炼连接执行了一次公开新闻查询，有效结果为 15,848 字节，转交的工具内容含来源 URL。超限路径由假结果验证。
