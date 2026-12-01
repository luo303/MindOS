-- 先锁表再检查，防止旧实例在检查与切换之间插入待审批项。
LOCK TABLE agent_approvals IN SHARE ROW EXCLUSIVE MODE;

DO $$ BEGIN
    IF EXISTS (
        SELECT 1 FROM agent_approvals
        WHERE batch_id IS NULL AND (status = 'approved' OR (status = 'pending' AND expires_at > now()))
    ) THEN
        RAISE EXCEPTION 'legacy approvals still active; drain them before retiring the legacy runtime';
    END IF;
END $$;

-- 不重写历史行，也不影响外键清理历史行上的会话／消息引用。
CREATE FUNCTION prevent_legacy_approval_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    IF NEW.batch_id IS NULL AND NEW.status IN ('pending', 'approved') THEN
        RAISE EXCEPTION 'new approvals must belong to a native batch';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER agent_approvals_native_writes_only
    BEFORE INSERT OR UPDATE OF status, batch_id ON agent_approvals
    FOR EACH ROW EXECUTE FUNCTION prevent_legacy_approval_write();
