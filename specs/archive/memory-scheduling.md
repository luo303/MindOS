# 长期记忆提炼调度

> Status: Implemented
> 归档仅供追溯；现行机制见 [MindOS 架构](../../docs/architecture.md)，细节以代码为准。

长期记忆提炼是独立于对话回复的后台工作。对话只登记待办，不等提炼模型返回。**同一账号的不同会话各自调度，提炼出的记忆在账号内跨会话使用。** 这条链路不负责单会话摘要、聊天历史检索或回答时的记忆召回；这些边界见[长期记忆 v2](memory-v2.md)和[会话记忆](conversation-memory.md)。

PostgreSQL 保存待办、调度状态和 Outbox；调度器判断何时派发；Outbox Relay 把到期消息送入 RabbitMQ；Worker 消费消息并提炼。空闲时间和租约都存于 PG，不依赖进程内的会话定时器，也不由 RabbitMQ 决定。

## 一行调度记录表示什么

`memory_schedule` 按 `(owner_id, conversation_id)` 唯一，一行是**一个会话反复使用的调度状态**，不是某次派发的任务，也不是一条记忆。一个会话可以同时有多条 `memory_turns` 待办，并先后产生多个 Outbox 消息。

| `memory_schedule` 字段 | 含义 |
|---|---|
| `owner_id`、`conversation_id` | 会话所属账号和会话 ID，组成主键。 |
| `due_at` | 走空闲路径时最早可派发的时间。登记新消息或结束本轮时刷新到 5 分钟后；成功提交后没有已答完的待办则设为 `infinity`。`infinity` 不代表关掉记忆。 |
| `lease_until` | 这次派发对调度器的保护截止时间。非空说明会话有对应的派发状态，不代表已投递到 RabbitMQ，也不代表 Worker 正在执行。`NULL` 或到期时，只解除重复派发限制。 |
| `running` | 当前代次已被 Worker 认领时为 `true`；它不是心跳，Worker 崩溃后也可能暂时保持 `true`。 |
| `generation` | 代次标记，用来判断消息或结果是否仍有效。调度器发新任务时递增；新消息作废旧任务时也会递增。它不是重试次数。 |
| `through_seq` | 当前批次可读取的用户消息序号上界。派发时按最早的至多 `batch_limit` 个已答完待办计算；登记新消息或重试原消息不重算。它不是已处理进度。 |
| `attempts` | 会话连续派发计数，包含首次，最多 4 次。新用户消息、批次成功和成功缩小批次时清零。 |
| `batch_limit` | 当前派发最多取多少个已答完待办，默认 8；为适应模型输出容量可以暂时调小，成功提交后恢复 8。 |

`memory_turns` 记录待处理轮次：`message_id` / `message_seq` 指向用户消息，`model_id` 用于定位模型配置，`started_at` 是登记时间；正常答完写入 `answer_id` 和 `finished_at`。长消息用 `source_offset` 和 `window_size` 续跑，最后一段处理完才删除待办并记录 `memory_extractions` 回执。回执说明提炼处理完成，不保证一定产生了新记忆。

## 调度流程图

```mermaid
flowchart TD
    chat["用户消息落库：记忆开启时同事务登记待办，刷新 due_at，清零会话派发次数"]
    chat --> oldTask{"Worker 已认领，或已有已完成轮次积压满 20 分钟？"}
    oldTask -->|"是"| keep["保留已有代次和租约"]
    oldTask -->|"否"| supersede["已有调度行换代并清租约；旧任务失效，待办保留"]
    keep --> reply{"本轮正常答完？"}
    supersede --> reply
    reply -->|"是"| finish["写 answer_id 和 finished_at，due_at 再推到 5 分钟后"]
    reply -->|"失败或停止"| discard["刷新 due_at，删除本轮占位，不拿本轮提炼"]

    finish --> scan["PG 调度器持续扫描，约每秒一轮"]
    discard -.-> scan
    scan --> ready{"有已答完的待办、无有效租约、派发次数未满 4，且满足空闲或积压条件？"}
    ready -->|"否"| wait["暂不派发，下一轮再查"]
    wait -.-> scan
    ready -->|"是"| dispatch["同事务：新代次、会话派发次数加一、计算 through_seq、设 15 分钟租约、写新 Outbox"]
    dispatch --> relay["Outbox Relay 到期后投递 RabbitMQ"]
    relay --> claim{"Worker 可认领且能读到批次待办？"}
    claim -->|"否"| skip["不提炼，例如消息已被新代次替换"]
    claim -->|"是"| run["认领时设 running 为 true，租约改为 90 秒；只读批次范围内已答完的待办"]
    run --> result{"处理结果？"}
    result -->|"正常完成"| current{"提交前代次仍有效？"}
    current -->|"是"| commit["事务保存结果并完成待办或推进游标；清租约、运行状态和会话派发次数"]
    current -->|"否"| stale["旧结果不写入"]
    commit -.-> scan
    result -->|"输出达上限且可拆小"| split["保留待办并缩小批次或文本窗口，清租约和会话派发次数"]
    split -.-> scan
    result -->|"已认领后正常报错"| release["保留待办，释放运行状态，设 15 分钟补派租约"]
    release --> retry{"原消息是否已经失败 3 次？"}
    retry -->|"否"| requeue["原 Outbox 消息重排：首次失败等 3 秒，第二次等 6 秒"]
    requeue --> relay
    retry -->|"是"| recover["原消息停止重试；等租约无效，再按派发条件检查"]
    run -->|"进程退出或卡住"| recover
    recover -.-> scan
```

图中从聊天指向扫描表示状态可以被下一次扫描看见，并不表示调度器要等这轮回复完成才开始运行。关闭账号或会话的长期记忆后，不再登记适用范围内的新轮次，同时清理待办并使旧任务失效；已保存的记忆不会因此撤销。

## 首次派发与补派用同一套条件

下面四项必须**同时**成立：

1. 当前会话至少有一条 `answer_id` 非空的待办轮次。
2. `lease_until` 为 `NULL` 或不晚于当前时间。
3. `memory_schedule.attempts < 4`。
4. 满足以下任一路径：**空闲**（`due_at` 已到，且没有最近一天内开始但未结束的轮次），或**积压**（至少有一条已答完的待办，其 `finished_at` 距今满 20 分钟）。

**20 分钟只让调度器不再等会话空闲，不会跳过有效租约或派发上限。** 租约到期也不会单独触发派发。`due_at` 和 `lease_until` 独立更新，谁先到都可能。

调度器用行锁锁住选中的会话、跳过已被其他实例锁定的行，在同一事务里更新 `memory_schedule` 并写入 `memory.extract_batch` Outbox。消息只带账号、会话和 `generation`，不携带聊天正文。Worker 认领时核对记忆开关、代次、`running = false`、租约非空和空闲或积压条件。**认领旧消息要求租约非空，但不要求租约仍未过期**：如果没有补派换代，迟到的当前代次仍可认领。模型调用在事务外，提交时再锁行确认代次和运行状态，已被换代的 Worker 不能写回结果。

## 租约与两层重试

| 阶段 | `lease_until` 如何设置 | 为什么 |
|---|---|---|
| 调度器派发新任务 | 派发时起 15 分钟 | 给 Outbox 投递和队列等待预留时间，避免每秒重复派发。 |
| Worker 认领 | 从认领时重新算 90 秒 | 按模型调用 60 秒加前后操作 30 秒余量设计。租约到期只允许调度器重新评估，不终止旧 Worker。 |
| Worker 认领后正常报错 | 从释放运行状态时起 15 分钟 | 留时间给同一消息走执行重试。这 15 分钟拦的是**调度器另派**，不是让原消息等 15 分钟才重试。 |
| 批次成功或成功缩小 | 清为 `NULL` | 将调度权交还给扫描器。如果还有待办，下一批仍按正常派发条件判断。 |

- **执行重试**：消费者把同一个 `message_id`、同一个 `generation` 的 Outbox 消息重新排期。`outbox.attempts` 只计重新排期，首次为 0，最多重排两次；第 3 次执行失败后不再重排，待办保留。RabbitMQ 消费外层仍尝试 ACK，不靠 RabbitMQ 自动重试。若报错发生在成功认领并取到待办之前，例如 Worker 忙，仍走执行重试，但不会按认领后的失败路径更新会话租约。
- **调度器补派**：原消息耗尽、一直没投递成功或 Worker 崩溃时，待办仍在。租约无效并且派发条件成立，调度器才创建**新的** `message_id`、递增 `generation` 并重算批次范围。4 次会话派发用完后不自动再派；同会话新消息可清零计数恢复调度。
- **发布失败是独立计数**：Relay 发不进 RabbitMQ 时按 `outbox.publish_attempts` 退避，第 10 次计次失败标记该消息投递失败；通道不可用时待发消息不扣次数。它不占 Worker 的 `outbox.attempts`，也不直接改会话调度状态。

## 示例：为什么 10:20 满 20 分钟，10:22 才能补派

| 时间 | 会话发生了什么 |
|---|---|
| 10:00 | 一轮回答完成，最早待办的 `finished_at = 10:00`。 |
| 10:05 | 会话已空闲 5 分钟，首次派出消息 A。 |
| 10:07 | A 第 3 次执行失败，从这次报错起将租约设到 **10:22**。A 不再重试，待办没删。 |
| 10:20 | 最早待办满 20 分钟，不再需要等空闲；租约仍有效，所以不能另派。 |
| 10:21 | 用户新发的这一轮答完，把 `due_at` 推到 **10:26**。新消息到来时旧轮次已积压满 20 分钟，所以保留原租约。 |
| 10:22 | 租约到期；仍有待办和派发额度，且积压条件成立。调度器可以另发消息 B，不必等到 10:26。如果这时没有积压满 20 分钟的轮次，就不能凭租约到期而派发。 |

排查时先按 `(owner_id, conversation_id)` 看调度行和待办，再按 `generation` 对照批次、按 `message_id` 串联 Outbox 投递和 Worker 日志。`outbox.status = 1` 只表示发布成功，`consumed_messages` 也可能来自执行重试耗尽；是否真正处理完一轮，以 `memory_extractions`、待办游标及批次日志为准。

代码入口：[登记与派发](../../backend/internal/memory/schedule.go)、[认领和提交](../../backend/internal/memory/batch.go)、[窗口续跑](../../backend/internal/memory/continuation.go)、[Outbox Relay](../../backend/internal/outbox/relay.go)、[消费重试](../../backend/internal/dispatch/consumer.go)。
