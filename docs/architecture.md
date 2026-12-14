# MindOS 现行架构

本文说明仓库中已经落地的架构。代码、配置和迁移是现状的依据；开发流程见 [AGENTS.md](../AGENTS.md)，历史决策和故障记录见 [开发记录](history.md) 与 [归档索引](../specs/archive/README.md)。

## 模块划分

MindOS 是集中部署的多用户 Web 应用：一套服务端供所有用户通过浏览器访问，每个账号是独立的数据边界；不提供离线模式或本地优先同步。代码形态是模块化单体：Go 服务处理 HTTP、SSE 和后台消费，React SPA 独立构建。`cmd/server` 手工装配依赖，`router` 注册路由，协议层校验输入并传递请求上下文，业务层管理规则和事务边界。数据库迁移由独立的 `cmd/migrate` 执行。

| 模块 | 职责 |
| --- | --- |
| `auth` | 注册开关、密码、数据库会话、身份和 CSRF 检查 |
| `knowledge` | Markdown、纯文本和笔记入库，切分、向量化、混合检索 |
| `chat`、`chatmodel` | 会话、消息、历史上下文、SSE、审批恢复；模型配置与密钥管理 |
| `agent`、`approval`、`todo` | 原生模型循环、工具与预算；审批记录；个人待办 |
| `memory` | 长期记忆、版本与证据、候选确认、异步提炼和召回 |
| `stats` | 只读聚合统计：工作台概览、问答时间序列、知识与记忆分布、跨模块活动流 |
| `outbox`、`dispatch`、`task`、`reaper` | 可靠投递、消费编排、任务状态与对账 |
| `platform`、`httpx` | 基础设施连接及客户端；统一响应与错误，`httpx` 不引用其他项目包 |

入口和接口以 [启动装配](../backend/cmd/server/main.go) 及 [路由表](../backend/internal/router/router.go) 为准。部署依赖以 [Compose](../deployments/docker-compose.yml) 和 [环境变量示例](../backend/.env.example) 为准。

## 数据、检索与异步任务

- **PostgreSQL 存事实，MinIO 存导入文件原文。** 文档元数据、分块与码点偏移落库；引用用分块定位。笔记正文属于文档记录。应用从元数据查对象，不把 MinIO 当业务事实库。
- **切分与向量化分成两条任务。** 切分和排队写在同一事务；外部 embedding 在事务外执行。没配置模型仍可入库；向量化失败不作废分块。单独重算向量不会更换分块 ID，重切则可能使旧引用失效。
- **读模型可重建，不参与业务事务。** `SEARCH_BACKEND=native` 使用 PostgreSQL 检索；`es` 使用 Elasticsearch，关键词与向量结果按排名融合。ES 以 `owner_id` 过滤，冷层消息还按会话与序号过滤；没有 embedding 时仍可走关键词。当前 Compose 镜像用 `analysis-smartcn`，不是 IK。
- **事务写事实与 Outbox，RabbitMQ 负责投递。** `tasks` 追踪文档处理状态，消费者使用条件更新和消费回执处理重复投递，Reaper 检查未收口任务。不要把 Outbox 已投递当成业务已经执行完成。
- **发布确认和执行结果分开。** Relay 在 Broker 确认且没有退回时才记录 `sent`，消费侧在业务结果、终态或后续重试已持久化后才 ACK；否则 NACK 并重新入队。知识库的 `document_search_sync` 与文档变更同事务更新，队列唤醒之外还有到期补扫。按版本更新 ES 分块槽位，删除写入无正文的版本墓碑，刷新确认后才记录 `synced`。升级和补偿命令见 [README](../README.md#outbox-与知识库-es-同步)。
- **RabbitMQ 连接统一恢复。** 后端启动失败或运行中断线时由 `RabbitManager` 重新拨号，发布通道及消费者订阅随新连接重建。旧连接上的未确认消息仍由 Outbox 负责后续投递。

## 账号隔离与接口

- 一个账号就是一个隔离域。浏览器使用 HttpOnly Cookie 对应数据库会话，撤销会话无需维护 JWT 黑名单。路由从登录态取得账号 ID，显式传到服务和持久层；用户查询不能根据 ID 零值省掉 owner 条件。跨账号资源按不存在处理。
- 认证入口按客户端 IP 做滑动窗口限流。默认使用进程内计数；`AUTH_RATE_LIMIT_BACKEND=redis` 时改用 Redis ZSET 共享窗口，Redis 故障由熔断器降级到进程内计数。客户端 IP 只采信 `AUTH_TRUSTED_PROXIES` 中代理写入的转发头，默认直接使用连接地址；否则伪造 `X-Forwarded-For` 可以绕过限流。
- `auth` 从固定的 GitHub API 获取数字用户 ID，加载或按注册策略创建 GitHub 专属账号，再签发 MindOS 会话。密码账号与 GitHub 专属账号分别拥有工作区，可以使用相同邮箱。两种登录都由 `users.id` 确定业务数据归属。
- `platform/oauth` 提供授权码、PKCE、短期一次性状态及令牌交换。`mcp` 按账号和连接加密保存外部授权，读取有效凭据后走原 MCP 传输。GitHub 登录和 MCP 授权各自使用专用回调和状态绑定。
- 用户可配对话模型；API Key 加密存储，不在响应或日志中输出。可选 `query_knowledge` 经独立只读角色和 PostgreSQL RLS 查文档元数据，不读正文或执行写操作；普通业务查询仍使用应用层隔离。
- JSON API 使用 `httpx` 信封；SSE 使用 `type`、`seq`、`payload`。`request_id` 和安全的错误分类用于服务端排查，界面显示可处理的错误说明，不展示底层技术字段。
- `stats` 提供 `/stats/overview`、`/stats/qa`、`/stats/knowledge`、`/stats/memory` 与 `/activity`，所有查询都是只读聚合，并显式带 `owner_id`。`/stats/qa` 用 `generate_series` 补齐缺失日期，保证图表时间轴连续；`/activity` 在同一 SQL 中合并文档导入、记忆创建、待办完成和会话开始，排序与 limit 在数据库完成。工作台前端只消费这些接口，不在浏览器里扫描列表计算统计。新增能力不引入数据库迁移。

## 对话、Agent 与记忆

1. `POST /api/v1/ask` 提供单轮流式问答；聊天页使用 `POST /api/v1/conversations/:id/messages`。多轮将用户消息落库，读最近消息；启用 ES 时可注入滚动摘要与冷层相关原文。摘要与长期记忆是两套独立机制。
2. Go 原生 Agent 按每次请求的上下文窗口、输出预留和估算余量做容量校验，并管理模型轮次、工具次数和调用超时；累计 token 用量用于记录，不作为停止条件。模型自主决定是否检索，后台不做强制预检索或引用裁决；引用编号只映射本轮可见的真实分块。
3. 有写工具时保存本轮断点、已有正文和有序审批项。UI 先选完各项决定，统一 `POST /api/v1/approval-batches/:id/decisions`；后端验证整批、认领后按原调用顺序继续。拒绝项不执行；已提交的写入不会因恢复而重做。单轮 `/ask` 不注册写工具。
4. Agent 运行时把 `reasoning_content` 与工具调用前的正文记为思考过程，按轮次发送 `agent_status` 的 `thinking`、`tool_started`、`tool_ended` 增量（参数预览、结果摘要、状态、耗时和实时统计）；收尾 `done.trace` 与 assistant 消息同次写入 `messages.trace`，审批断点随 `agent.State` 保存并在恢复后继续追加。前端时间线在流式期间默认展开、完成后收起；旧消息没有 trace 时不显示区块，思考文本不会混入最终回答。回答卡片不在底部重复显示过程状态；首包前只有一个紧凑的等待提示，过程事件出现后由顶部时间线承接。模型 `reasoning_content` 按实际 chunk 以 `thinking_delta` 下发并按轮次合并显示；轮次结束的整段 `thinking` 与 `done.trace` 分别保证旧客户端兼容和最终事实源。
5. 长期记忆按账号跨会话使用。开启记忆时，候选证据来自已正常完成的轮次；提炼在后台进行，通常空闲 5 分钟后派发，最老已完成轮次积压 20 分钟可走积压路径。明确的新事实可按账号模式自动保存；推断、冲突和修改等待确认。候选、归档、过期条目不参与召回。
6. ES 模式的长期记忆读模型为 `<prefix>-memories`，与会话冷层和知识分块分开。每个记忆版本和有效向量的写入在同一 PG 事务追加 `search.memory.sync`，消费者按当前版本更新索引；文本不等向量。`MEMORY_ES_RECALL_ENABLED=true` 后，`search_memory` 各路先按账号、状态、期限过滤，PG 批量校验拟输出的当前版本，再做 RRF 和截断。ES 不可用时不走 PG 候选查询；提炼查重、短画像、审批恢复仍用原有 PG 路径。回填与回退见 [README](../README.md#长期记忆-es-召回)，取舍与验证结果见 [归档](../specs/archive/memory-es-recall/evaluation.md)。

前端把查询缓存与正在生成的会话级状态分开；SPA 内切页不取消回答，整页刷新或关闭连接会中断在途 SSE。审批是持久化的恢复边界，普通回答流没有任意断点续传。状态合并和踩坑见 [前端状态](design/frontend-state.md)。

## 外接 MCP 工具

- `mcp` 管理账号自己的连接、凭据、工具目录和授权，`platform/mcp` 负责受限的公网 Streamable HTTP。聊天服务每轮按账号快照全部已启用连接的授权工具。目录快照从本地读取，实际调用时再以远端目录复核工具指纹。
- MCP 复用会话审批和 SSE。外部写入不进入数据库事务：先原子登记单次发送许可，再出站调用，最后在短事务里写回执、审批结果并推进游标。旧代次不能写回、结果不明不重发。回执保留原始发送许可的请求编号。
- 恢复沿用本轮快照中仍有效的授权。已完成轮次的自动记忆提炼只读取用户原文，调用 MCP 的轮次沿用同一规则。公网接入限制、可用版本和回退步骤见 [MCP 设计归档](../specs/archive/mcp-tools/design.md) 与 [README](../README.md#外接-mcp)。
- 工具点权限：`disabled`、`approval_required`、`trusted_read`、`trusted_all`。`trusted_read` 要求工具声明只读且非破坏性（`blocks_trusted_read`）；`trusted_all` 由用户显式开启，允许读写工具免审批直接执行，仍校验绑定并写 `tool_audits`，但不生成审批批次或外部写入回执。连接级预设（始终询问 / 允许只读工具 / 允许所有工具）通过 `PUT /mcp/connections/:id/permission` 批量设置，连接视图实时派生 `always_ask`、`read_only`、`all`、`custom`、`unset`，不做独立的连接权限存储。

## 数据模型概览

| 领域 | 主要表 | 用途 |
| --- | --- | --- |
| 账号 | `users`、`sessions`、`github_identities` | 账号、可撤销登录态与 GitHub 专属身份 |
| 知识 | `documents`、`document_chunks` | 元数据、正文关系、分块与位置、向量 |
| 对话 | `conversations`、`messages`、`conversation_summaries` | 会话、历史原文和滚动摘要 |
| 模型与运行 | `chat_models`、`qa_runs`、`tool_audits` | 模型配置、问答结果与用量、工具审计 |
| 审批与待办 | `agent_approval_batches`、`agent_approvals`、`todos` | 批次和 JSON 断点、单项决定、个人待办 |
| 外接 MCP | `mcp_connections`、`mcp_tools`、`mcp_write_receipts` | 账号连接、逐工具授权、外部写入回执 |
| 长期记忆 | `memories`、`memory_versions`、`memory_candidates`、`memory_evidence`、`memory_vectors` | 当前条目、版本、待确认变更、来源和向量 |
| 记忆调度 | `memory_settings`、`memory_conversation_settings`、`memory_schedule`、`memory_turns`、`memory_extractions` | 策略、待提炼轮次、调度状态与消费回执 |
| 异步 | `outbox`、`consumed_messages`、`tasks` | 投递队列、消费去重与文档任务状态 |

`agent_checkpoints` 保留给旧运行时的历史记录，现行运行时不读写。新旧审批数据的切换约束见 [迁移 0030](../backend/migrations/0030_native_approval_batches.up.sql) 与 [迁移 0031](../backend/migrations/0031_retire_legacy_approvals.up.sql)。字段、外键和索引以 [SQL 迁移](../backend/migrations/) 为准。
