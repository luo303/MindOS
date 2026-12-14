UPDATE mcp_providers
SET issuer = '', updated_at = now()
WHERE slug = 'github' AND issuer = 'https://github.com/login/oauth';

COMMENT ON COLUMN mcp_providers.issuer IS '授权服务 Issuer；GitHub 等无 MCP 元数据的服务商留空。';
COMMENT ON COLUMN mcp_providers.require_issuer IS '回调是否必须携带并匹配 issuer（RFC 9207）；v1 内置服务商通用 false，GitHub 场景豁免 iss 校验。';
