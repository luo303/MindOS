# 对话页展示思考过程：设计

Status: Implemented

需求入口：[requirements.md](requirements.md)。在对应章节注明需求编号；不适用的章节写明原因。

## 方案与取舍

- 现状：
  - 流式解析只统计 `ReasoningContent` 的字节数后丢弃（`backend/internal/agent/model_client.go:155-166`），`ModelMessage` 没有推理字段。
  - 工具进度只发 `kind`/`tool`/`call_id`（`backend/internal/agent/progress.go`），执行处虽然计算了 `ToolResult.LatencyMS`（`runtime_tools.go:158`），但没有传出参数、结果摘要和耗时。
  - `State` 已有 `Iterations`、`ToolCalls`、`Messages`；`state.Answer` 把所有模型轮次的正文都拼进去（`runtime.go:175`）。
  - `messages` 只有正文、引用与失败信息（`conversation_model.go:40-57`），历史接口直接序列化 `Message`（`conversation_handler.go:141`）；刷新后过程不可见。
  - SSE 使用 `type`/`seq`/`payload` 信封（`chat/handler.go:91-150`），`agent_status` 目前只承载工具开始/结束。
- 选定方案：
  1. **采集**：`ModelTurn` 增加 `Reasoning`（仅采集，不进入后续模型请求与断点）；`State` 增加 `Trace []TraceItem` 与 `ElapsedMS`；`ToolProgress` 扩展为可携带轮次、参数预览、结果摘要、状态与耗时。参数与摘要由每个工具自己的 summarizer 生成，避免把原始大结果塞进事件。
  2. **正文与思考分离**：模型轮次结束时判断——有工具调用则该轮正文与 `reasoning_content` 都记为 thinking，且不累加进 `state.Answer`；没有工具调用才累加为最终回答。流式正文仍按现状实时发送 `delta`，轮次结束时发送 `thinking` 事件，前端把刚流出的该段文本从正文移到时间线；这样既不牺牲逐字输出，也保证最终回答纯净（R-02）。
  3. **增量事件**：沿用 `agent_status`，新增可选字段与 `thinking` 类型；每条事件附带 `stats`（轮次/工具次数/累计保持时长），前端实时更新摘要。`done` 携带最终 `trace` 快照，前端以它为准覆盖 live 累积，避免丢事件或乱序（R-01、R-04）。
  4. **持久化**：`messages` 新增 `trace jsonb`；成功、失败、撤回的 assistant 消息都在同一写入中尽力保存；审批暂停把 trace 放进 `agent.State` 随断点保存，恢复后继续追加（R-05、R-06、R-07）。
  5. **展示**：新增 `agent-trace.tsx` 时间线组件，live 与历史共用；流式默认展开，完成后默认收起；按工具类型给图标、动作标题、结果摘要与耗时（R-08、R-09）。
- 备选：
  - 只展示 `reasoning_content`、不处理 interleaved content：实现简单，但普通模型（无 reasoning 字段）的过程说明仍混在正文里，且截图的核心形态无法还原；不选。
  - 逐 token 广播思考：事件量随 token 线性增长，SSE 与前端重渲染成本高；改为按模型轮次整段发送。
  - 新建 `message_traces` 表：需要额外关联与事务，而 trace 与单条 assistant 消息一一对应；用 JSONB 列更简单。
  - 让前端在 `tool_started` 时自行猜测并移动正文：依赖启发式且恢复后不一致；改为服务端在轮次结束时发送确定性的 `thinking` 事件。

## 接口定义

| 需求 | 调用方与接口 | 请求与校验 | 响应、错误和兼容性 |
| --- | --- | --- | --- |
| R-01、R-03、R-04 | SSE `agent_status`（现有事件） | 服务端内部产生；`payload.kind` 取值 `tool_started`、`tool_ended`、`thinking` | `tool_started`：`{kind, tool, call_id, iteration, arguments?, stats}`；`tool_ended`：`{kind, tool, call_id, iteration, status, duration_ms, summary, detail?, stats}`；`thinking`：`{kind, iteration, source, text, stats}`。原有 `kind`/`tool`/`call_id` 保留，新增字段全部可选。 |
| R-01、R-08 | SSE `done`（现有事件） | 服务端收尾时产生 | 新增可选 `trace`：`{rounds, tool_calls, elapsed_ms, items[]}`；无 trace（如旧路径）时不带该字段。其余字段不变。 |
| R-05 | `GET /api/v1/conversations/:id/messages` | 归属校验不变（`owner_id`） | 每条 assistant 消息新增可选 `trace` 对象，形状同上；旧消息为 `null`/缺省。user 消息不带。 |
| R-06 | 审批暂停与恢复内部接口 | `agent.State` JSON 新增 `trace`、`elapsed_ms` 字段 | 旧断点缺字段时按空 trace 处理；状态版本号不变（新增字段向后兼容） |

### trace 数据形状

```json
{
  "rounds": 3,
  "tool_calls": 5,
  "elapsed_ms": 158000,
  "items": [
    { "kind": "thinking", "iteration": 1, "source": "content", "text": "我先查一下知识库。" },
    { "kind": "tool", "iteration": 1, "tool": "search_knowledge", "call_id": "call_x",
      "arguments": "{\"query\":\"人形机器人\"}", "status": "ok",
      "summary": "找到 12 个匹配片段，来自 3 个文档", "duration_ms": 320 },
    { "kind": "thinking", "iteration": 2, "source": "reasoning", "text": "……" }
  ]
}
```

- `rounds` = `State.Iterations`；`tool_calls` = `State.ToolCalls`；`elapsed_ms` = 模型调用与工具执行时长累加，**不含**等待用户审批的时间。
- `status` 取值：`running`、`ok`、`failed`、`rejected`、`invalid`、`unavailable`、`paused`。
- `source` 取值：`content`（工具前正文）、`reasoning`（`reasoning_content`）。

## 数据模型

- 迁移（下一个空号；当前最新 `0040`，若与内置 MCP 服务商规格并行，按实际落库顺序取号）：
  - 正向：`ALTER TABLE messages ADD COLUMN trace jsonb;`
    `COMMENT ON COLUMN messages.trace IS 'Agent 本轮思考过程快照：轮次、工具调用次数、耗时与时间线项；仅 assistant 消息写入，旧消息为 NULL。';`
  - 回滚：`ALTER TABLE messages DROP COLUMN trace;`
  - 不回填历史消息。
- Go 模型：`Message.Trace RawJSON`（`gorm:"column:trace;type:jsonb"`，`json:"trace,omitempty"`）。`appendMessage` 增加 trace 参数；写入前限制大小（64 KiB），超限丢弃较早的 detail 或整条 thinking 直到满足上限。
- 事务边界：trace 与 assistant 消息同一条 INSERT；写失败按现有策略只记日志，不影响已生成回答（R-07）。审批恢复的断点里 trace 随 `State` JSON 保存，不单独建表。

## 核心流程

1. `runner.loop` 每次调用模型前记录开始时间；`stream()` 返回后把耗时累加到 `State.ElapsedMS`。
2. `modelClient.stream` 把 `delta.ReasoningContent` 收集到 `ModelTurn.Message.Reasoning`，继续逐字发送 `delta.Content`。
3. 轮次结束：
   - 若该轮有 `Calls`：把 `Reasoning` 与 `Content`（若有）分别追加为 thinking 项；通过 progress 发送 `thinking` 事件；**不**累加 `state.Answer`。
   - 若该轮无 `Calls`：`state.Answer += Content`（保持现状），`Reasoning` 仍记为 thinking 并发送事件。
4. 工具执行：开始发送 `tool_started`（含参数预览）；执行后用工具自己的 summarizer 生成摘要，发送 `tool_ended`（含 status、耗时、摘要）；两者都附带 `stats`。
5. 完成：service 从 `State` 组装最终 trace，放进 `done.trace`，并与 assistant 消息一起落库。
6. 审批暂停：`State.Trace` 随断点保存；恢复时从同一 `State` 继续，事件与历史衔接。
7. 历史加载：`ListMessages` 返回 `trace`；前端 `turnsFromMessages` 把它挂到对应 turn，初始收起。

## 异常路径

| 场景 | 预期状态和保护 | 恢复或终止策略 | 验证方式 |
| --- | --- | --- | --- |
| 客户端断开 / SSE 写失败 | 现有策略：写失败中止本轮；已执行工具的真实结果以落库审计为准 | 用户重试产生新一轮 trace；断点恢复仍可继续 | 现有 SSE 写失败测试回归 |
| 进程崩溃 | 普通问答：未落库的轮次整体丢失（现状）；审批暂停：trace 已在断点中，恢复后继续 | 恢复逻辑不重放已提交步骤 | 审批恢复测试 |
| 工具执行失败 | 步骤 status=`failed`，摘要为可读错误；模型按现有逻辑收到失败文本 | 继续循环或由模型改参 | 各工具失败用例断言摘要 |
| trace 序列化 / 落库失败 | 只记日志；回答、裁决、错误状态不受影响 | 不重试；下次回答重新采集 | 失败注入测试 |
| trace 超限 | 按 NFR-02 截断（先省略 detail，再省略较早 thinking，最后截断列表） | 保证 JSON 合法且可渲染 | 超长内容单测 |
| 敏感参数 | summarizer 对 `token`/`secret`/`api_key`/`authorization`/`password` 等键值脱敏为 `[redacted]` | 只影响展示与落库，不改工具实际参数 | 脱敏单测 |

## 对现有模块的影响

- `backend/internal/agent`：`ModelTurn`、`State`、`ToolProgress`、`runtime.go`、`runtime_tools.go`、`model_client.go`、`builder.go`（各工具 summarizer）；既有工具执行、审批、预算逻辑不变。
- `backend/internal/chat`：SSE 事件载荷、`done`、assistant 消息写入、失败路径；`conversation_model.go` 与迁移。
- `frontend`：`api/types.ts`、`conversation-stream.ts`、`conversation-state.ts`、`turn-card.tsx`、新增 `agent-trace.tsx`、`agent-progress.ts` 的 reducer 与类型；现有工具步骤折叠 UI 被替换。
- 保持不变：`state.Answer` 的最终回答语义（只更纯净）、审批批次状态机、SSE 信封、`owner_id` 隔离、工具审计、限流与预算。
- 回归：现有 chat/agent 测试全量通过；迁移评论验收测试；旧消息无 trace 时界面与现在一致。

## 待确认问题

- TODO：一次性 `/ask` 入口只做 live trace、不落库，是否符合预期。
- TODO：完成后默认收起；如希望默认展开，需要增加本地偏好。
