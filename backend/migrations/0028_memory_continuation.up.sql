ALTER TABLE memory_schedule ADD COLUMN batch_limit integer NOT NULL DEFAULT 8 CHECK (batch_limit BETWEEN 1 AND 8);
ALTER TABLE memory_turns
    ADD COLUMN finished_at timestamptz,
    ADD COLUMN source_offset integer NOT NULL DEFAULT 0 CHECK (source_offset >= 0),
    ADD COLUMN window_size integer NOT NULL DEFAULT 2000 CHECK (window_size BETWEEN 128 AND 2000);

UPDATE memory_turns t SET finished_at = m.created_at
FROM messages m WHERE m.owner_id = t.owner_id AND m.id = t.answer_id;
CREATE INDEX memory_turns_finished_idx ON memory_turns(owner_id, conversation_id, finished_at) WHERE answer_id IS NOT NULL;
