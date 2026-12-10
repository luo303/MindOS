-- 已删除的历史绑定和旧会话只能从升级前备份恢复。
LOCK TABLE users IN SHARE MODE;

DO $$
BEGIN
    IF EXISTS (SELECT email FROM users GROUP BY email HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'duplicate account emails prevent restoring global email uniqueness';
    END IF;
END $$;

DROP INDEX users_email_uniq;
CREATE UNIQUE INDEX users_email_uniq ON users (email);

COMMENT ON COLUMN users.email IS '统一存为小写的登录邮箱。';
COMMENT ON TABLE github_identities IS 'GitHub 账号与 MindOS 账号的一对一登录绑定。';
COMMENT ON COLUMN github_identities.user_id IS '绑定的 MindOS 账号 ID，关联 users.id。';
COMMENT ON TABLE oauth_flows IS '等待回调的一次性 OAuth 流程，供 GitHub 登录、账号绑定和 MCP 授权使用。';
