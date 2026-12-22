CREATE TABLE goals (
    id TEXT PRIMARY KEY, title TEXT NOT NULL,
    objective TEXT NOT NULL,
    plan_json TEXT NOT NULL DEFAULT '[]',
    schedule TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active',
    question TEXT NOT NULL DEFAULT '',
    session_id TEXT NOT NULL,
    next_check_at DATETIME,
    last_check_at DATETIME, last_check_status TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX goals_session ON goals(session_id);
CREATE TABLE goal_notes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    goal_id TEXT NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
    note TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX goal_notes_goal ON goal_notes(goal_id, id);
