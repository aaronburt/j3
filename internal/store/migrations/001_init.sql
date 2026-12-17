CREATE TABLE sessions (
    id TEXT PRIMARY KEY, title TEXT NOT NULL,
    provider TEXT NOT NULL, model TEXT NOT NULL,
    working_dir TEXT NOT NULL DEFAULT '/workspace',
    compaction_summary TEXT NOT NULL DEFAULT '',
    compacted_before_id INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    content_text TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL,
    tool_call_id TEXT,
    tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX messages_session ON messages(session_id, id);
CREATE VIRTUAL TABLE messages_fts USING fts5(
    content_text, session_id UNINDEXED, content='messages', content_rowid='id'
);
CREATE TRIGGER messages_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, content_text, session_id) VALUES (new.id, new.content_text, new.session_id);
END;
CREATE TRIGGER messages_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content_text, session_id) VALUES ('delete', old.id, old.content_text, old.session_id);
END;
CREATE TRIGGER messages_au AFTER UPDATE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content_text, session_id) VALUES ('delete', old.id, old.content_text, old.session_id);
    INSERT INTO messages_fts(rowid, content_text, session_id) VALUES (new.id, new.content_text, new.session_id);
END;
CREATE TABLE cron_jobs (
    id TEXT PRIMARY KEY, name TEXT NOT NULL,
    schedule TEXT NOT NULL,
    prompt TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
    max_steps INTEGER NOT NULL DEFAULT 15, enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at DATETIME, last_status TEXT NOT NULL DEFAULT '',
    last_session_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE egress_allowlist (
    domain TEXT PRIMARY KEY, added_by TEXT NOT NULL DEFAULT 'system',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE egress_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT, domain TEXT NOT NULL,
    method TEXT NOT NULL, allowed INTEGER NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE settings (
    key TEXT PRIMARY KEY, value_blob BLOB NOT NULL,
    encrypted INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
