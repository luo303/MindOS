-- The old application only understands bearer authentication. Disable the corresponding grants.
DELETE FROM mcp_tools USING mcp_connections
 WHERE mcp_tools.owner_id = mcp_connections.owner_id AND mcp_tools.connection_id = mcp_connections.id
   AND mcp_connections.auth_mode = 'oauth';
UPDATE mcp_connections SET enabled = false, version = version + 1 WHERE auth_mode = 'oauth';
ALTER TABLE mcp_connections
    DROP CONSTRAINT mcp_oauth_credentials,
    DROP COLUMN oauth_refresh_until,
    DROP COLUMN oauth_grant_cipher,
    DROP COLUMN oauth_secret_cipher,
    DROP COLUMN oauth_issuer,
    DROP COLUMN oauth_client_id,
    DROP COLUMN auth_mode;
DROP TABLE github_identities;
