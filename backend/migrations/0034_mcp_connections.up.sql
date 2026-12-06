CREATE TABLE mcp_connections (
    id              bigserial   PRIMARY KEY,
    owner_id        bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name            text        NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 200),
    endpoint        text        NOT NULL CHECK (octet_length(endpoint) BETWEEN 1 AND 2048),
    bearer_cipher   bytea,
    enabled         boolean     NOT NULL DEFAULT false,
    version         bigint      NOT NULL DEFAULT 1 CHECK (version > 0),
    catalog_version bigint      NOT NULL DEFAULT 1 CHECK (catalog_version > 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_id, id)
);

CREATE TABLE mcp_tools (
    id                  bigserial PRIMARY KEY,
    owner_id            bigint    NOT NULL,
    connection_id       bigint    NOT NULL,
    name                text      NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 256),
    description         text      NOT NULL CHECK (octet_length(description) <= 1024),
    input_schema        jsonb,
    annotations         jsonb,
    fingerprint         text      NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    version             bigint    NOT NULL DEFAULT 1 CHECK (version > 0),
    policy              text      NOT NULL DEFAULT 'disabled'
                                  CHECK (policy IN ('disabled', 'approval_required', 'trusted_read')),
    unsupported_reason  text      NOT NULL DEFAULT '',
    blocks_trusted_read boolean   NOT NULL DEFAULT false,
    FOREIGN KEY (owner_id, connection_id) REFERENCES mcp_connections (owner_id, id) ON DELETE CASCADE,
    UNIQUE (owner_id, connection_id, name),
    CHECK (policy = 'disabled' OR (unsupported_reason = '' AND input_schema IS NOT NULL)),
    CHECK (policy <> 'trusted_read' OR NOT blocks_trusted_read)
);
