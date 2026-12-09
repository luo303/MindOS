# Lore 上下文与调用上限设计

Status: Approved

[需求](requirements.md)

## 单次模型请求

R-01、R-02。每次生成前估算当前消息和本次工具定义的 token。窗口减去估算余量和用户输出上限或默认输出预留中的较大值，是输入预算。显式 max_tokens 必须小于模型窗口。超限返回 context_window_exceeded，保留本轮已有结果与审计。累计 usage 继续落库。模型请求只传用户显式设置的 max_tokens。旧环境变量 AGENT_TOKEN_BUDGET 停止读取。

部署配置提供 AGENT_CONTEXT_WINDOW、AGENT_OUTPUT_RESERVE、AGENT_CONTEXT_MARGIN 和 AGENT_MAX_STEPS。迁移给 chat_models 增加可空的 context_window。模型配置填写正整数时覆盖部署窗口，空值选用部署默认。旧记录以空值升级。设置页读取相同的部署值。

## 工具、审批和时限

R-03 至 R-05。运行时和审批决定共用 24 项上限，数据库断点继续保留工具版本、完整参数和回执。审批租约调到 180 秒，每次外部调用和模型生成前继续刷新。MCP 预检、目录刷新和授权发现采用 20 秒预算，正式执行采用 30 秒预算。OAuth 回调换令牌 HTTP 最长 30 秒，预检内的令牌续期受 20 秒预检上下文约束。设置 API 的等待预算为 30 秒。工具返回文本和结构化结果共用 32 KiB。

请求完成入口校验后发送 SSE 注释，并在等待期间每 10 秒发送注释。心跳与事件写出串行，退出前停止并回收。SSE 数据事件保留原契约。
