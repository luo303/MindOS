CREATE TABLE agent_approval_batches (
    id bigserial PRIMARY KEY,
    owner_id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    user_message_id bigint NOT NULL,
    chat_model_id bigint NOT NULL,
    run_key text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'resuming', 'continued', 'completed', 'failed', 'expired')),
    state jsonb,
    partial_answer text NOT NULL DEFAULT '',
    memory_enabled boolean NOT NULL,
    generation integer NOT NULL DEFAULT 0,
    lease_until timestamptz,
    expires_at timestamptz NOT NULL,
    response jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_id, conversation_id, id),
    FOREIGN KEY (owner_id, conversation_id) REFERENCES conversations(owner_id, id) ON DELETE CASCADE,
    FOREIGN KEY (owner_id, user_message_id) REFERENCES messages(owner_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX agent_approval_batches_one_active
    ON agent_approval_batches(owner_id, conversation_id) WHERE status IN ('pending', 'resuming');

ALTER TABLE agent_approvals
    ADD COLUMN batch_id bigint,
    ADD COLUMN batch_position integer,
    ADD COLUMN call_ordinal integer,
    ADD COLUMN tool_call_id text,
    ADD COLUMN decision text CHECK (decision IN ('approve', 'reject')),
    ADD FOREIGN KEY (owner_id, conversation_id, batch_id)
        REFERENCES agent_approval_batches(owner_id, conversation_id, id) ON DELETE CASCADE,
    ADD CHECK (batch_id IS NULL OR (conversation_id IS NOT NULL AND batch_position IS NOT NULL
        AND call_ordinal IS NOT NULL AND tool_call_id IS NOT NULL));

CREATE UNIQUE INDEX agent_approvals_batch_position ON agent_approvals(batch_id, batch_position) WHERE batch_id IS NOT NULL;
DROP INDEX agent_approvals_one_pending_per_conversation;
CREATE UNIQUE INDEX agent_approvals_one_pending_per_conversation
    ON agent_approvals(conversation_id) WHERE status = 'pending' AND batch_id IS NULL;

ALTER TABLE tool_audits
    ALTER COLUMN conversation_id DROP NOT NULL,
    ADD FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE,
    ADD COLUMN call_ordinal integer,
    ADD COLUMN generation integer NOT NULL DEFAULT 0,
    ADD COLUMN phase text NOT NULL DEFAULT 'execute',
    ADD COLUMN latency_ms bigint NOT NULL DEFAULT 0,
    ADD COLUMN request_id text NOT NULL DEFAULT '';
