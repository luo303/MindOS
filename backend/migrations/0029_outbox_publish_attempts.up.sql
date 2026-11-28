-- 旧 attempts 混合了执行和投递失败，无法可靠拆分，保守保留原执行额度。
ALTER TABLE outbox ADD COLUMN publish_attempts integer NOT NULL DEFAULT 0 CHECK (publish_attempts >= 0);
