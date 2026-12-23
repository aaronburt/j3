-- Marks a goal's own chat, which is listed with the goal and not among the chats, even once the goal is gone.
ALTER TABLE sessions ADD COLUMN goal INTEGER NOT NULL DEFAULT 0;
UPDATE sessions SET goal = 1 WHERE id IN (SELECT session_id FROM goals)
    OR (title LIKE 'Goal: %' AND EXISTS (
        SELECT 1 FROM messages m WHERE m.session_id = sessions.id AND m.role = 'user' AND m.content_text LIKE 'Check in on my saved goal %'));
-- The app is simple enough to be used on its card, without opening it.
ALTER TABLE apps ADD COLUMN card INTEGER NOT NULL DEFAULT 0;
-- Counts saves, so a page that loaded older data cannot overwrite newer.
ALTER TABLE apps ADD COLUMN state_rev INTEGER NOT NULL DEFAULT 0;
