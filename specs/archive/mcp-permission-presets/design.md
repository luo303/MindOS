# MCP 权限快捷键：设计

Status: Draft

需求入口：[requirements.md](requirements.md)。下文按需求编号说明取舍与契约。

## 方案与取舍

- 现状：
  - 工具级策略是权限事实源：`mcp_tools.policy` 只允许 `disabled` / `approval_required` / `trusted_read`（`backend/migrations/0034_mcp_connections.up.sql`）。
  - `tool.authorized()` 只把 `approval_required` 和未触发 `blocks_trusted_read` 的 `trusted_read` 视为可用（`backend/internal/mcp/binding.go`）。
  - Agent 只把 `approval_required` 装配为提案工具，把 `trusted_read` 装配为直接调用工具（`backend/internal/agent/external_tools.go`）；直接调用仍经 `journal.Commit` 写 `tool_audits`，但不生成审批批次或 `mcp_write_receipts`（`backend/internal/chat/batch_journal.go`）。
  - 前端逐工具下拉位于连接展开区（`frontend/src/pages/settings/mcp-connections.tsx`），没有连接级入口。
- 选定方案：
  1. 新增工具策略 `trusted_all`。它和 `trusted_read` 一样通过 `authorized()` 和绑定校验，但不受 `blocks_trusted_read` 限制；Agent 将它装配为直接调用工具。
  2. 权限预设不单独持久化。批量接口把预设翻译成每个受支持工具的目标策略；连接视图再从当前工具策略派生 `permission`。现有逐工具策略仍是唯一事实源，避免连接字段与工具字段不一致，也避免新增“权限模式”迁移。
  3. 预设只作用于受支持工具（`unsupported_reason == ""` 且 schema 非空），并会启用当前被禁用的受支持工具；未受支持工具永远保持 `disabled`。
  4. `all` 是显式的免审批能力：不生成提案、不生成写回执，但仍校验账号、连接/工具版本与指纹，仍写工具审计。高风险提示由前端确认与 Toast 承担，接口不增加“风险确认”布尔字段，避免把安全语义藏在客户端可伪造的字段里。
  5. 已有 `SetPolicy` 继续接受逐工具修改；选择 `trusted_all` 时同样走高风险确认。混合策略自然表现为 `custom`。
- 备选：
  - 在 `mcp_connections` 新增持久化 `permission` 字段：需要额外定义新工具继承、逐工具覆盖和模式漂移规则，复杂度高于收益；不选。
  - 前端循环调用现有工具 PATCH：非原子、部分失败会留下混合权限，且工具多时请求数不可控；不选。
  - 复用 `trusted_read` 表示“允许所有”：会绕过 `blocks_trusted_read` 的既有安全含义，并让审计无法区分读信任与全信任；不选。

## 接口定义

| 需求 | 调用方与接口 | 请求与校验 | 响应、错误和兼容性 |
| --- | --- | --- | --- |
| R-01～R-03、R-07 | 前端 → `PUT /api/v1/mcp/connections/:id/permission` | JSON `{"mode":"always_ask"\|"read_only"\|"all"}`；登录用户，连接必须属于当前账号；服务端校验 mode 枚举与受支持工具是否存在 | 成功 `200`，`httpx.OK` 返回更新后的 `ConnectionView`（含 `permission` 与工具新版本）；未知 mode 或无受支持工具 `400 MCP_INVALID_ARGUMENT`；跨账号/不存在 `404`；事务失败 `500` |
| R-04 | 前端 → `GET /api/v1/mcp/connections`、创建/更新/刷新/授权返回 | 无新增请求字段 | `ConnectionView.permission` 为新增字段，旧客户端忽略；`permission` 取值见下表 |
| R-05 | `cmd/server` → Agent 运行时 | `mcp.ToolBinding.Policy` 原样映射为 `agent.ExternalTool.Policy`，新增值 `trusted_all` | 直接调用，无提案/批次/写回执；绑定失效返回现有冲突错误 |
| R-06 | 前端 → `PATCH /api/v1/mcp/connections/:id/tools/:toolID` | 现有 `{"version":n,"policy":"trusted_all"}`；仅受支持工具可设 | 成功返回 `ToolView`；unsupported 或版本冲突沿用现有 `400/409` |
| R-09、R-10 | 前端页面 | `all` 与逐工具 `trusted_all` 先弹确认；确认后才调用接口 | 成功 Toast；失败显示既有错误 Toast，不改变本地选择 |

`ConnectionView.permission` 派生规则（按顺序判断）：

1. 没有受支持工具 → `unset`。
2. 所有受支持工具都是 `approval_required` → `always_ask`。
3. 每个受支持工具满足“`trusted_read_allowed=true` 且策略为 `trusted_read`”或“`trusted_read_allowed=false` 且策略为 `approval_required`” → `read_only`。
4. 所有受支持工具都是 `trusted_all` → `all`。
5. 其他情况（混合策略、含 `disabled` 的受支持工具、只有部分工具被批量设置）→ `custom`。

`trusted_read_allowed` 沿用现有定义：受支持且 `!blocks_trusted_read`。任何受支持工具被禁用都会使模式变为 `custom`，因为预设会启用所有受支持工具。

## 数据模型

- `mcp_tools.policy` 的 CHECK 扩展为：
  ```sql
  CHECK (policy IN ('disabled', 'approval_required', 'trusted_read', 'trusted_all'))
  ```
- 新增迁移 `backend/migrations/0044_mcp_tool_trusted_all.up.sql` / `.down.sql`：
  - 正向上删除旧 `mcp_tools_policy_check`，添加新约束，并更新 `mcp_tools.policy` 的中文注释，写明 `trusted_all` 表示“免审批直接执行，包括写操作”。
  - 回滚先把 `trusted_all` 降级为 `approval_required`，再恢复旧约束；不删除工具或连接。
- 不新增表、列或索引；`(owner_id, connection_id)` 唯一性与级联删除不变。
- 事务边界：批量权限设置在单个事务中完成。先 `SELECT ... FOR UPDATE` 锁定连接行，再按连接读取并锁定工具行，更新变化的策略与版本；按 `mcp_tools.version` 条件更新防止覆盖并发写。
- 并发：`SetPolicy` 已经先锁连接再锁工具；`SetPermission` 使用相同顺序，最后提交者生效。重复设置同一预设不更新任何行，版本不变。

## 核心流程

1. 前端从连接行选择预设；`all` 先展示高风险确认，其余模式直接提交。
2. Handler 校验登录账号、连接 ID 与 JSON；调用 `Service.SetPermission(ctx, ownerID, connectionID, mode)`。
3. 服务在事务中锁定连接并读取工具；按模式计算目标策略：
   - `always_ask`：所有受支持工具 → `approval_required`。
   - `read_only`：受支持且 `trusted_read_allowed` → `trusted_read`；其余受支持 → `approval_required`。
   - `all`：所有受支持工具 → `trusted_all`。
   - 未受支持工具不参与，保持 `disabled`。
4. 仅对策略变化的工具执行 `policy` 更新并 `version+1`；无受支持工具返回参数错误。
5. 提交后重新读取工具，返回 `ConnectionView`，其中 `permission` 按派生规则计算。
6. Agent 加载工具时，`trusted_all` 与 `trusted_read` 一起进入直接调用分支；调用前仍执行 `loadBinding` 的版本/指纹校验，执行结果写入 `tool_audits`。
7. 前端在成功回调中刷新连接查询；`all` 成功显示高风险 Toast，并在连接行保留可见的“所有工具免审批”提示。

## 异常路径

| 场景 | 预期状态和保护 | 恢复或终止策略 | 验证方式 |
| --- | --- | --- | --- |
| 批量更新中途数据库失败 | 事务回滚，所有工具保持原策略和版本 | 用户重试；不会留下部分预设 | 注入更新失败，断言无变化 |
| 并发设置预设或逐工具修改 | 连接行锁串行化；版本条件更新失败则整个事务回滚 | 前端刷新后重试 | 并发测试断言最终状态一致 |
| 连接没有受支持工具 | 不更新、不猜测模式 | 返回 400，前端提示先刷新目录 | 服务/前端测试 |
| Agent 调用时连接或工具版本已变 | `bindingTarget` 返回冲突，不执行外部调用 | 用户重新发起本轮或刷新目录 | 既有绑定冲突测试 + trusted_all 分支 |
| 直接调用已发出但审计失败 | 外部操作可能已发生；返回失败并终止本轮，不自动重试 | 用户核对外部服务状态后手动重试 | 失败注入；提示文案沿用“不要自动重试外部操作” |
| 回滚迁移时存在 `trusted_all` | 策略降级为 `approval_required`，恢复旧 CHECK | 工具仍可用，但写操作恢复逐次审批 | 迁移回滚测试 |

## 对现有模块的影响

- `backend/internal/mcp`：`Policy` 常量、`authorized()`、`SetPolicy` 校验、`ConnectionView`、连接视图派生、Handler/路由、批量接口与测试。
- `backend/internal/agent`：新增 `ExternalTrustedAll`，直接调用装配分支扩展；不得改变 `approval_required` 的提案与恢复路径。
- `backend/internal/chat`：`trusted_all` 不进入 `mcp_write_receipts`；`tool_audits` 继续由 `journal.Commit` 写入。审批批次、暂停、恢复代码不改。
- `backend/internal/router`：新增权限预设路由；现有 MCP 路由顺序与鉴权不变。
- `frontend/src/api`：新增 `MCPPermissionMode`、`ConnectionView.permission`、`setMCPPermission`。
- `frontend/src/pages/settings/mcp-connections.tsx`：连接行权限选择、`all` 确认、逐工具 `trusted_all`、高风险 Toast/提示；内置服务商通过既有「管理」展开后使用同一控件。
- 测试：MCP 服务/Handler 集成、Agent 外部工具、Chat 审计与无回执、迁移、前端设置页。
- 保持不变：`owner_id` 隔离、OAuth 与 Bearer 连接流程、审批批次状态机、SSE 契约、工具目录上限、错误信封和日志脱敏。

## 待确认问题

- 无。
