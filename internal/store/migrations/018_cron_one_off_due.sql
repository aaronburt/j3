-- When a one-off job is due (Unix seconds, NULL until the scheduler sets it)
-- and how often its run has been started, so that a restart does not lose it.
ALTER TABLE cron_jobs ADD COLUMN due_at INTEGER;
ALTER TABLE cron_jobs ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
