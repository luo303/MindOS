# 历史设计与评测归档

本目录保存已经落地的旧设计、方案取舍和验证记录，不为已有功能补写规格。`Status: Implemented` 表示相应能力在当时已经落地，不表示原文的每个细节仍现行。先看 [现行架构](../../docs/architecture.md)，以代码、配置和迁移为准，不按归档文档修改代码。

| 主题 | 归档文档 |
| --- | --- |
| 隔离与检索 | [多租户](multi-tenancy.md)、[检索架构](search-architecture.md)、[分块向量化](embedding.md)、[只读 SQL 工具](sql-query-tool.md) |
| 问答演进 | [初版 RAG](rag.md)、[ReAct 自主检索](react-agent.md)、[原生 Agent 运行时与批量审批](native-agent-runtime.md)、[Lore 上下文与调用上限](lore-capacity/requirements.md)、[对话思考过程](chat-agent-trace/requirements.md)、[思考增量流式输出](chat-streaming-thinking/requirements.md) |
| 会话与长期记忆 | [会话记忆](conversation-memory.md)、[固定偏好首版](long-term-memory.md)、[开放长期记忆 v2](memory-v2.md)、[提炼调度](memory-scheduling.md)、[长期记忆 ES 召回](memory-es-recall/requirements.md) |
| 账号与外部授权 | [GitHub 独立账号](third-party-login/requirements.md)、[Lore 外接 MCP 工具](mcp-tools/requirements.md)、[GitHub 登录与 MCP OAuth](oauth/design.md) |
| 认证防护 | [登录限流 Redis 滑动窗口与可信代理](redis-auth-rate-limit/requirements.md) |
| 异步链路 | [Outbox 发布确认及索引补偿](outbox-publisher-confirm/design.md)、[RabbitMQ 自动恢复](rabbitmq-reconnect/design.md) |
| 前端重构 | [Linear 风格界面与 stats 只读统计](linear-ui-rewrite/requirements.md)、[设置子页面拆分](settings-subpages/lite.md) |
| 历史评测 | [检索与长会话记忆测评](retrieval-eval-2026-11-19.md)，仅代表当次样本与环境 |
