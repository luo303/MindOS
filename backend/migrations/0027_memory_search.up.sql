CREATE TABLE memory_vectors (
    owner_id bigint NOT NULL,
    memory_id bigint NOT NULL,
    version integer NOT NULL,
    model_key text NOT NULL,
    embedding vector(1024),
    retry_at timestamptz,
    PRIMARY KEY (owner_id, memory_id),
    FOREIGN KEY (owner_id, memory_id) REFERENCES memories(owner_id,id) ON DELETE CASCADE
);

CREATE TABLE tool_audits (
    id bigserial PRIMARY KEY,
    owner_id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    checkpoint_id text NOT NULL,
    tool_name text NOT NULL,
    outcome text NOT NULL,
    result_count integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (owner_id, conversation_id) REFERENCES conversations(owner_id,id) ON DELETE CASCADE
);
CREATE INDEX tool_audits_conversation_idx ON tool_audits(owner_id, conversation_id, id);
