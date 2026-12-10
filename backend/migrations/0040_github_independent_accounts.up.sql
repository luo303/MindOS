-- 旧会话没有记录登录方式，撤销受旧绑定影响的密码账号会话。
WITH removed_links AS (
    DELETE FROM github_identities g
    USING users u
    WHERE g.user_id = u.id AND u.password_hash <> '!github-only'
    RETURNING g.user_id
)
DELETE FROM sessions s USING removed_links r WHERE s.user_id = r.user_id;

DELETE FROM oauth_flows WHERE purpose = 'github_link';

DROP INDEX users_email_uniq;
CREATE UNIQUE INDEX users_email_uniq ON users (email) WHERE password_hash <> '!github-only';

COMMENT ON COLUMN users.email IS '统一存为小写。密码账号用邮箱登录且邮箱唯一，GitHub 专属账号的邮箱用于展示。';
COMMENT ON TABLE github_identities IS 'GitHub 数字用户 ID 与其在 MindOS 中的专属账号。';
COMMENT ON COLUMN github_identities.user_id IS 'GitHub 专属账号 ID，关联 users.id。';
COMMENT ON TABLE oauth_flows IS '等待回调的一次性 OAuth 流程，供 GitHub 登录和 MCP 授权使用。';
