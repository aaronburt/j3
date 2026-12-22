-- What the activity page needs from messages that have since been deleted. The
-- id is the deleted message's id (never reused), so the feed reads both tables
-- as one. Messages deleted before this migration are not recoverable.
CREATE TABLE activity_log (
    id INTEGER PRIMARY KEY,
    session_id TEXT NOT NULL,
    title TEXT NOT NULL,
    parent_title TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL,
    content_text TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL DEFAULT '{}',
    tool_call_id TEXT,
    cost_usd REAL NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL
);
CREATE INDEX activity_log_session ON activity_log(session_id, id);
