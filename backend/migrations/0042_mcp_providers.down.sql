-- 降级 0042：旧版服务（0037）不了解 provider 连接。先清掉 provider 连接与其工具，
-- 再收紧回原 mcp_oauth_credentials 约束，否则 GitHub 这类「有 secret 无 issuer」的行会违反旧约束。
DELETE FROM mcp_tools USING mcp_connections
 WHERE mcp_tools.owner_id = mcp_connections.owner_id AND mcp_tools.connection_id = mcp_connections.id
   AND mcp_connections.provider IS NOT NULL;
DELETE FROM mcp_connections WHERE provider IS NOT NULL;

-- 先删新约束再删 provider 列：DROP COLUMN 会隐式级联删除引用该列的约束，
-- 若反过来执行，显式 DROP CONSTRAINT 会因约束已随列消失而报 42704。
ALTER TABLE mcp_connections DROP CONSTRAINT mcp_oauth_credentials;

DROP INDEX mcp_connections_owner_provider_idx;
ALTER TABLE mcp_connections DROP COLUMN provider;

ALTER TABLE mcp_connections ADD CONSTRAINT mcp_oauth_credentials CHECK (
    (auth_mode = 'bearer' AND oauth_client_id = '' AND oauth_issuer = '' AND oauth_secret_cipher IS NULL
        AND oauth_grant_cipher IS NULL AND oauth_refresh_until IS NULL)
    OR (auth_mode = 'oauth' AND oauth_client_id <> '' AND bearer_cipher IS NULL
        AND (oauth_secret_cipher IS NULL OR oauth_issuer <> '')
        AND (oauth_grant_cipher IS NOT NULL OR NOT enabled))
);

DROP TABLE mcp_providers;