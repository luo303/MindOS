CREATE TABLE mcp_providers (
    id                     bigserial   PRIMARY KEY,
    slug                   text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND octet_length(slug) <= 64),
    name                   text        NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 200),
    description            text        NOT NULL DEFAULT '' CHECK (octet_length(description) <= 1024),
    docs_url               text        NOT NULL DEFAULT '' CHECK (octet_length(docs_url) <= 2048),
    auth_mode              text        NOT NULL DEFAULT 'oauth' CHECK (auth_mode IN ('oauth')),
    endpoint               text        NOT NULL CHECK (octet_length(endpoint) BETWEEN 1 AND 2048),
    authorization_endpoint text        NOT NULL CHECK (octet_length(authorization_endpoint) BETWEEN 1 AND 2048),
    token_endpoint         text        NOT NULL CHECK (octet_length(token_endpoint) BETWEEN 1 AND 2048),
    token_auth_methods     text        NOT NULL DEFAULT '' CHECK (octet_length(token_auth_methods) <= 256),
    scopes                 text        NOT NULL DEFAULT '',
    issuer                 text        NOT NULL DEFAULT '' CHECK (octet_length(issuer) <= 2048),
    require_issuer         boolean     NOT NULL DEFAULT false,
    client_id              text        NOT NULL DEFAULT '' CHECK (octet_length(client_id) <= 2048),
    client_secret_cipher   bytea,
    enabled                boolean     NOT NULL DEFAULT false,
    sort_order             integer     NOT NULL DEFAULT 0,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    CHECK (auth_mode = 'oauth' AND (client_secret_cipher IS NULL OR (client_id <> '' AND client_secret_cipher <> ''))),
    CHECK ((client_id = '') = (client_secret_cipher IS NULL))
);

COMMENT ON TABLE  mcp_providers                    IS '部署方可无重启变更的内置 MCP 服务商目录与 OAuth 凭据；凭据加密，仅部署方通过运维命令读写。';
COMMENT ON COLUMN mcp_providers.id                 IS '服务商主键；mcp_connections.provider 外键引用此列。';
COMMENT ON COLUMN mcp_providers.slug               IS '全局唯一的服务商标识，用于 connect 路由与连接表关联；无语义含义。';
COMMENT ON COLUMN mcp_providers.name               IS '用户可见服务商名称。';
COMMENT ON COLUMN mcp_providers.description        IS '设置页表格里展示的一句话说明。';
COMMENT ON COLUMN mcp_providers.docs_url           IS '官方接入/MCP 文档地址，未配置时作为用户跳转入口；空字符串表示无。';
COMMENT ON COLUMN mcp_providers.auth_mode          IS '连接采用的鉴权方式，本版固定为 oauth。';
COMMENT ON COLUMN mcp_providers.endpoint           IS 'MCP 服务端点，仅接受公网 HTTPS。';
COMMENT ON COLUMN mcp_providers.authorization_endpoint IS '固定 OAuth 授权端点，pinned 流程不动态发现。';
COMMENT ON COLUMN mcp_providers.token_endpoint     IS '固定 OAuth 令牌端点，pinned 流程不动态发现。';
COMMENT ON COLUMN mcp_providers.token_auth_methods IS '令牌端点支持的可选客户端鉴权方法列表，取 client_secret_post/basic/none，逗号分隔；空表示由凭据自动决定。';
COMMENT ON COLUMN mcp_providers.scopes             IS '授权申请的 scopes，空格分隔；Asana 等要求空传的服务商留空。';
COMMENT ON COLUMN mcp_providers.issuer             IS '授权服务 Issuer；GitHub 等无 MCP 元数据的服务商留空。';
COMMENT ON COLUMN mcp_providers.require_issuer     IS '回调是否必须携带并匹配 issuer（RFC 9207）；v1 内置服务商通用 false，GitHub 场景豁免 iss 校验。';
COMMENT ON COLUMN mcp_providers.client_id          IS '部署方 OAuth App 的 client id（明文存，非密钥）。';
COMMENT ON COLUMN mcp_providers.client_secret_cipher IS '部署方 OAuth App 的 client secret，AEAD 加密；永不回显。';
COMMENT ON COLUMN mcp_providers.enabled            IS '服务商是否对用户可连接；未配置或已停用时不提供 connect。';
COMMENT ON COLUMN mcp_providers.sort_order         IS '设置页表格内的展示顺序。';
COMMENT ON COLUMN mcp_providers.created_at         IS '服务商记录创建时间；迁移种入与运维命令新增时写入。';
COMMENT ON COLUMN mcp_providers.updated_at         IS '服务商记录最后更新时间；运维命令更新时刷新。';

-- v1 内置服务商元数据（2026-12-13 按官方文档核实，种子数据约定见:
-- specs/archive/mcp-builtin-providers/design.md）。client_id/client_secret 为空，
-- 由部署方用 mcp-provider set 补齐凭据并 enable。
INSERT INTO mcp_providers
    (slug, name, description, docs_url, auth_mode,
     endpoint, authorization_endpoint, token_endpoint, token_auth_methods,
     scopes, issuer, require_issuer,
     client_id, client_secret_cipher, enabled, sort_order)
VALUES
    ('github', 'GitHub', 'GitHub Copilot MCP 服务端，读取仓库与 Issue。',
     'https://docs.github.com/en/copilot/how-tos/provide-context/use-mcp-in-your-ide/set-up-the-github-mcp-server',
     'oauth',
     'https://api.githubcopilot.com/mcp/',
     'https://github.com/login/oauth/authorize',
     'https://github.com/login/oauth/access_token',
     'client_secret_post',
     'repo read:org',
     '', false,
     '', NULL, false, 0),
    ('notion', 'Notion', 'Notion MCP 服务端，查询与更新工作区页面。',
     'https://developers.notion.com/docs/get-started-with-mcp',
     'oauth',
     'https://mcp.notion.com/mcp',
     'https://api.notion.com/v1/oauth/authorize',
     'https://api.notion.com/v1/oauth/token',
     'client_secret_basic',
     '',
     'https://mcp.notion.com', false,
     '', NULL, false, 1),
    ('gitlab', 'GitLab', 'GitLab.com 的 MCP 服务端，读写项目与 Merge Request。',
     'https://docs.gitlab.com/user/gitlab_duo/model_context_protocol/mcp_server/',
     'oauth',
     'https://gitlab.com/api/v4/mcp',
     'https://gitlab.com/oauth/authorize',
     'https://gitlab.com/oauth/token',
     'client_secret_post',
     'mcp',
     'https://gitlab.com', false,
     '', NULL, false, 2),
    ('asana', 'Asana', 'Asana v2 MCP 服务端，管理任务与项目。',
     'https://developers.asana.com/docs/connecting-mcp-clients-to-asanas-v2-server',
     'oauth',
     'https://mcp.asana.com/v2/mcp',
     'https://app.asana.com/-/oauth_authorize',
     'https://app.asana.com/-/oauth_token',
     'client_secret_post',
     '',
     'https://app.asana.com', false,
     '', NULL, false, 3);

ALTER TABLE mcp_connections
    ADD COLUMN provider bigint REFERENCES mcp_providers (id) ON DELETE RESTRICT;

COMMENT ON COLUMN mcp_connections.provider IS '内置服务商 ID，NULL 表示用户自定义连接；同一账号每个服务商最多一条。';

CREATE UNIQUE INDEX mcp_connections_owner_provider_idx
    ON mcp_connections (owner_id, provider)
    WHERE provider IS NOT NULL;

-- 放宽 OAuth 检查约束：provider 连接允许「有 client secret 但无 issuer / 无动态发现 issuer」的形态（GitHub）。
-- 自定义连接（provider IS NULL）沿用 0037 原约束：有 secret 时必须给出 issuer，
-- secret 为空时允许 issuer 为空——这是自定义连接创建后尚未填全凭据的合法中间态，
-- 收紧它会破坏现有创建路径并让 INSERT 报错（而非服务层的 ErrInvalidOAuthConfig）。
-- 任何 oauth 连接无 grant 时必须未启用。
ALTER TABLE mcp_connections DROP CONSTRAINT mcp_oauth_credentials;
ALTER TABLE mcp_connections ADD CONSTRAINT mcp_oauth_credentials CHECK (
    (auth_mode = 'bearer' AND oauth_client_id = '' AND oauth_issuer = '' AND oauth_secret_cipher IS NULL
        AND oauth_grant_cipher IS NULL AND oauth_refresh_until IS NULL)
    OR (auth_mode = 'oauth' AND oauth_client_id <> '' AND bearer_cipher IS NULL AND (
            (provider IS NULL AND (oauth_secret_cipher IS NULL OR oauth_issuer <> ''))
            OR (provider IS NOT NULL AND (oauth_secret_cipher IS NULL OR oauth_grant_cipher IS NOT NULL OR NOT enabled))
        )
        AND (oauth_grant_cipher IS NOT NULL OR NOT enabled))
);