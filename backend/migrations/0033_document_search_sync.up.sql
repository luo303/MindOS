CREATE TABLE document_search_sync (
    document_id bigint PRIMARY KEY,
    owner_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    desired_version bigint NOT NULL DEFAULT 1 CHECK (desired_version > 0),
    applied_version bigint NOT NULL DEFAULT 0 CHECK (applied_version BETWEEN 0 AND desired_version),
    slots integer NOT NULL DEFAULT 0 CHECK (slots >= 0),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'synced', 'failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at timestamptz NOT NULL DEFAULT now(),
    lease_token uuid,
    last_error text,
    synced_at timestamptz
);

CREATE INDEX document_search_sync_due_idx ON document_search_sync (available_at, document_id)
    WHERE status IN ('pending', 'running');
CREATE INDEX document_search_sync_owner_idx ON document_search_sync (owner_id, document_id);

INSERT INTO document_search_sync (document_id, owner_id, slots)
SELECT d.id, d.owner_id, COALESCE((SELECT max(c.seq) + 1 FROM document_chunks c WHERE c.document_id = d.id), 0)
FROM documents d;
