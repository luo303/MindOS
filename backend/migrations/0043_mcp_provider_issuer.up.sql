-- GitHub 的 OAuth App 回调会携带 RFC 9207 iss=https://github.com/login/oauth
-- （2026-12-14 从实际回调 URL 捕获；官方文档只列出 code/state，未列出 iss）。
-- 0042 种子把 issuer 留空，导致 CompleteOAuth 对“iss 出现但不匹配”的回调
-- 判为 issuer 失败，GitHub 授权永远无法完成。这里只修正仍是种子空值的行，
-- 不覆盖部署方自行配置的 issuer。
UPDATE mcp_providers
SET issuer = 'https://github.com/login/oauth', updated_at = now()
WHERE slug = 'github' AND issuer = '' AND require_issuer = false;

COMMENT ON COLUMN mcp_providers.issuer IS '授权服务 Issuer；回调携带 iss 时必须与此值匹配，GitHub 为 https://github.com/login/oauth。';
COMMENT ON COLUMN mcp_providers.require_issuer IS '回调是否必须携带并匹配 issuer（RFC 9207）；false 表示允许省略，但出现时仍须匹配。';
