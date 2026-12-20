ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT '';
CREATE INDEX sessions_parent ON sessions(parent_id) WHERE parent_id != '';
