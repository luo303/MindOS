DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM agent_approval_batches
        WHERE status IN ('pending', 'resuming') AND state->>'Version' = '2'
    ) THEN
        RAISE EXCEPTION 'resolve active MCP approval batches before rollback';
    END IF;
END $$;

DROP TABLE mcp_write_receipts;
UPDATE agent_approvals SET status = 'failed' WHERE status = 'unknown';
ALTER TABLE agent_approvals
    DROP CONSTRAINT agent_approvals_status_check,
    DROP CONSTRAINT agent_approvals_mcp_identity,
    DROP COLUMN mcp_target,
    DROP COLUMN mcp_binding_hash,
    DROP COLUMN mcp_arguments,
    ADD CONSTRAINT agent_approvals_status_check
        CHECK (status IN ('pending', 'approved', 'rejected', 'completed', 'expired', 'failed'));
