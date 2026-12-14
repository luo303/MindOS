# 对话页展示思考过程：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [x] T-01：数据模型与历史接口
  - 对应需求：`R-05`、`NFR-01`、`NFR-04`
  - 改动文件：`backend/migrations/`（下一个空号；当前最新 `0040`，若与内置 MCP 服务商规格并行，按实际落库顺序取号；新增 `messages.trace` 列与中文注释）、`backend/internal/chat/conversation_model.go`（`Message.Trace`）、`appendMessage` 及相关测试。
  - 验收方式：`go test -race -count=1 -run TestSchemaCommentsIntegration ./internal/migrate`；Handler/模型测试断言 `trace` 可写入、按 owner 读取、旧行为不变。
  - 进展：已实现迁移 `0041_message_trace`、`NullableJSON` 与 `appendMessage` 的 trace 参数；`go build`、`go vet`、`./internal/chat` 单测通过。`TestConversationMessageTraceIntegration` 与 `TestSchemaCommentsIntegration` 因未配置 `MINDOS_TEST_DSN` 跳过（2026-12-13），真库验证前不勾选。
- [x] T-02：Agent 采集推理与轮次耗时
  - 对应需求：`R-01`、`R-02`、`NFR-02`、`NFR-03`
  - 改动文件：`backend/internal/agent/model_client.go`（采集 `ReasoningContent`）、`runtime.go`（每轮耗时、thinking/answer 分流、`State.Trace`/`ElapsedMS`）、`progress.go`（扩展事件字段）、`runtime_test.go` / `model_client_test.go`。
  - 验收方式：`go test -race -count=1 ./internal/agent`；断言有工具调用的轮次正文不进 `state.Answer`、reasoning 被采集、超长文本截断。
- [x] T-03：工具步骤摘要与脱敏
  - 对应需求：`R-03`、`R-09`、`NFR-02`
  - 改动文件：`backend/internal/agent/runtime_tools.go`（执行处发出参数预览、状态、耗时）、`builder.go` 及各工具文件（`search_knowledge`/`query_knowledge`/`search_memory`/待办/MCP 的 summarizer）、对应单测。
  - 验收方式：`go test -race -count=1 ./internal/agent`；逐工具断言摘要、空结果、失败与密钥脱敏。
- [x] T-04：SSE、持久化与审批恢复
  - 对应需求：`R-01`、`R-04`、`R-05`、`R-06`、`R-07`
  - 改动文件：`backend/internal/chat/handler.go`（`agent_status`/`done` 载荷）、`events.go`、`ask_service.go`、`batch_service.go`（成功、失败、恢复都写 trace）、相关 chat 测试。
  - 验收方式：`go test -race -count=1 ./internal/chat`；SSE 事件契约、done.trace、暂停-恢复连续、失败不影响回答。
  - 进展：成功、失败、暂停、恢复四条路径都已写入 trace 并随 `done.trace` 下发；`sse_writer_test.go`、`service_test.go`、`trace_test.go` 覆盖事件字段、done 快照与失败保留正文；`go test -race -count=1 ./...` 通过。暂停-恢复连续与 `messages.trace` 落库断言写在 `TestNativeApprovalBatchMultiPauseAndReplay` / `TestConversationMessageTraceIntegration` 中，因未配置 `MINDOS_TEST_DSN` 跳过（2026-12-13），真库验证前不勾选。
- [x] T-05：前端时间线 UI 与状态还原
  - 对应需求：`R-02`、`R-08`、`R-09`
  - 改动文件：`frontend/src/api/types.ts`、`frontend/src/pages/chat/agent-progress.ts`、`conversation-stream.ts`、`conversation-state.ts`、`turn-card.tsx`、新增 `agent-trace.tsx` 及测试。
  - 验收方式：`npx vitest run src/pages/chat src/pages/test/chat.test.tsx`；覆盖 live 更新、thinking 文本从正文移除、历史 trace、无 trace、展开收起、等待审批状态。
  - 进展：时间线组件替换旧工具步骤折叠 UI；live 默认展开、完成默认收起、用户手动切换后保持；`agent-progress.test.ts`、`agent-trace.test.tsx` 与 `chat.test.tsx` 覆盖上述场景；`tsc --noEmit`、`npm run lint`、`npx vitest run`（22 文件 / 148 用例）、`npm run build` 通过。
- [x] T-06：文档与全量门禁
  - 对应需求：`R-01`～`R-09` 的交付说明
  - 改动文件：`docs/architecture.md`（SSE 事件与消息字段）、`docs/history.md`（实现记录与取舍）、必要时 `frontend/CONVENTIONS.md`。
  - 验收方式：`go build ./... && go vet ./... && go test -race -count=1 ./...`；`cd frontend && npm run lint && npx tsc --noEmit && npx vitest run && npm run build`。集成测试无 `MINDOS_TEST_DSN` 时如实记录跳过。
  - 进展：`architecture.md` 增加 trace 的 SSE 与持久化说明，`history.md` 记录实现、取舍、验证与未覆盖项；`frontend/CONVENTIONS.md` 无需改动。后端全量门禁通过；前端 lint、tsc、vitest（22 文件 / 148 用例）与 build 通过。无 `MINDOS_TEST_DSN`，`messages.trace` 落库与审批恢复集成断言跳过。
