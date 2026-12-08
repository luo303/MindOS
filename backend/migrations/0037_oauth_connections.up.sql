CREATE TABLE github_identities (
    github_user_id bigint PRIMARY KEY CHECK (github_user_id > 0),
    user_id bigint NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE
);

ALTER TABLE mcp_connections
    ADD COLUMN auth_mode text NOT NULL DEFAULT 'bearer' CHECK (auth_mode IN ('bearer', 'oauth')),
    ADD COLUMN oauth_client_id text NOT NULL DEFAULT '' CHECK (octet_length(oauth_client_id) <= 2048),
    ADD COLUMN oauth_issuer text NOT NULL DEFAULT '' CHECK (octet_length(oauth_issuer) <= 2048),
    ADD COLUMN oauth_secret_cipher bytea,
    ADD COLUMN oauth_grant_cipher bytea,
    ADD COLUMN oauth_refresh_until timestamptz,
    ADD CONSTRAINT mcp_oauth_credentials CHECK (
        (auth_mode = 'bearer' AND oauth_client_id = '' AND oauth_issuer = '' AND oauth_secret_cipher IS NULL
            AND oauth_grant_cipher IS NULL AND oauth_refresh_until IS NULL)
        OR (auth_mode = 'oauth' AND oauth_client_id <> '' AND bearer_cipher IS NULL
            AND (oauth_secret_cipher IS NULL OR oauth_issuer <> '')
            AND (oauth_grant_cipher IS NOT NULL OR NOT enabled))
    );
