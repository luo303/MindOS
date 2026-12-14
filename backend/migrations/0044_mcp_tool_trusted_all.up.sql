-- trusted_all 表示用户显式允许该工具免审批直接执行，包括写操作。
-- 读信任仍由 trusted_read 表达，并继续受 blocks_trusted_read 约束。
ALTER TABLE mcp_tools DROP CONSTRAINT mcp_tools_policy_check;
ALTER TABLE mcp_tools ADD CONSTRAINT mcp_tools_policy_check
    CHECK (policy IN ('disabled', 'approval_required', 'trusted_read', 'trusted_all'));

COMMENT ON COLUMN mcp_tools.policy IS '用户选择的调用权限，disabled 禁用、approval_required 每次审批、trusted_read 信任为只读、trusted_all 免审批直接执行（包括写操作）。';
