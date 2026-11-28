CREATE TABLE memory_schedule (
    owner_id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    due_at timestamptz NOT NULL,
    generation bigint NOT NULL DEFAULT 0,
    through_seq integer NOT NULL DEFAULT 0,
    lease_until timestamptz,
    running boolean NOT NULL DEFAULT false,
    attempts integer NOT NULL DEFAULT 0,
    PRIMARY KEY (owner_id, conversation_id),
    FOREIGN KEY (owner_id, conversation_id) REFERENCES conversations(owner_id, id) ON DELETE CASCADE
);
CREATE INDEX memory_schedule_due_idx ON memory_schedule(due_at) WHERE attempts < 4;

CREATE TABLE memory_turns (
    owner_id bigint NOT NULL,
    conversation_id bigint NOT NULL,
    message_id bigint NOT NULL,
    message_seq integer NOT NULL,
    model_id bigint NOT NULL,
    answer_id bigint,
    started_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, conversation_id, message_seq),
    FOREIGN KEY (owner_id, conversation_id) REFERENCES memory_schedule(owner_id, conversation_id) ON DELETE CASCADE,
    FOREIGN KEY (owner_id, message_id) REFERENCES messages(owner_id, id) ON DELETE CASCADE,
    FOREIGN KEY (owner_id, answer_id) REFERENCES messages(owner_id, id) ON DELETE CASCADE
);
