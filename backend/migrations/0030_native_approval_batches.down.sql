-- 有原生审批历史时不能直接降级给不理解批次的版本。
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM agent_approval_batches) THEN
        RAISE EXCEPTION 'native approval batches exist; downgrade is unsafe';
    END IF;
END $$;

DELETE FROM tool_audits WHERE conversation_id IS NULL;
ALTER TABLE tool_audits
    ALTER COLUMN conversation_id SET NOT NULL,
    DROP CONSTRAINT tool_audits_owner_id_fkey,
    DROP COLUMN call_ordinal,
    DROP COLUMN generation,
    DROP COLUMN phase,
    DROP COLUMN latency_ms,
    DROP COLUMN request_id;

DROP INDEX agent_approvals_one_pending_per_conversation;
DROP INDEX agent_approvals_batch_position;
ALTER TABLE agent_approvals DROP COLUMN batch_id, DROP COLUMN batch_position,
    DROP COLUMN call_ordinal, DROP COLUMN tool_call_id, DROP COLUMN decision;
CREATE UNIQUE INDEX agent_approvals_one_pending_per_conversation
    ON agent_approvals(conversation_id) WHERE status = 'pending';
DROP TABLE agent_approval_batches;
