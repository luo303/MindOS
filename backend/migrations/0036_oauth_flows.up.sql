CREATE TABLE oauth_flows (
    state_hash   bytea PRIMARY KEY CHECK (octet_length(state_hash) = 32),
    purpose      text NOT NULL,
    binding_hash bytea NOT NULL CHECK (octet_length(binding_hash) = 32),
    payload      bytea NOT NULL,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX oauth_flows_expiry_idx ON oauth_flows(expires_at);
