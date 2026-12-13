ALTER TABLE messages ADD COLUMN trace jsonb;
COMMENT ON COLUMN messages.trace IS 'Agent 本轮思考过程快照：轮次、工具调用次数、耗时与时间线项；仅 assistant 消息写入，旧消息为 NULL。';
