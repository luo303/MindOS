-- 回滚时把高风险的全信任降级为逐次审批，保留工具可用性。
UPDATE mcp_tools SET policy = 'approval_required' WHERE policy = 'trusted_all';

ALTER TABLE mcp_tools DROP CONSTRAINT mcp_tools_policy_check;
ALTER TABLE mcp_tools ADD CONSTRAINT mcp_tools_policy_check
    CHECK (policy IN ('disabled', 'approval_required', 'trusted_read'));

COMMENT ON COLUMN mcp_tools.policy IS '用户选择的调用权限，disabled 禁用、approval_required 每次审批、trusted_read 信任为只读。';
