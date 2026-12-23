-- What a check-in did and now understands, written by the assistant when it ends.
ALTER TABLE goal_notes ADD COLUMN summary TEXT NOT NULL DEFAULT '';
-- The plan steps, by text, that were finished with this entry.
ALTER TABLE goal_notes ADD COLUMN steps_json TEXT NOT NULL DEFAULT '[]';
-- When the check-in that wrote the entry began; NULL outside a check-in.
ALTER TABLE goal_notes ADD COLUMN checkin_at DATETIME;
