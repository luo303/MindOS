ALTER TABLE agent_approvals
    ADD COLUMN mcp_target jsonb,
    ADD COLUMN mcp_binding_hash text NOT NULL DEFAULT '',
    ADD COLUMN mcp_arguments text NOT NULL DEFAULT '',
    ADD CONSTRAINT agent_approvals_mcp_identity UNIQUE (owner_id, conversation_id, batch_id, id),
    DROP CONSTRAINT agent_approvals_status_check,
    ADD CONSTRAINT agent_approvals_status_check
        CHECK (status IN ('pending', 'approved', 'rejected', 'completed', 'expired', 'failed', 'unknown'));

CREATE TABLE mcp_write_receipts (
    approval_id bigint PRIMARY KEY,
    owner_id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    batch_id bigint NOT NULL,
    generation integer NOT NULL CHECK (generation > 0),
    status text NOT NULL CHECK (status IN ('in_flight', 'completed', 'not_executed', 'unknown')),
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    request_id text NOT NULL DEFAULT '',
    outcome text NOT NULL DEFAULT '',
    CONSTRAINT mcp_write_receipt_approval FOREIGN KEY (owner_id, conversation_id, batch_id, approval_id)
        REFERENCES agent_approvals(owner_id, conversation_id, batch_id, id) ON DELETE CASCADE
);

CREATE INDEX mcp_write_receipts_batch ON mcp_write_receipts(owner_id, conversation_id, batch_id);
