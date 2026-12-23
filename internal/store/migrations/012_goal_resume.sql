-- How a goal's last check-in ended: continue, needs_user, waiting, or empty
-- when it did not say.
ALTER TABLE goals ADD COLUMN state TEXT NOT NULL DEFAULT '';
-- When the heartbeat may next carry on with the goal's open steps. NULL means
-- there is nothing to do until the user answers or the schedule comes round.
ALTER TABLE goals ADD COLUMN resume_at DATETIME;
-- Goals left half done by earlier versions are picked up by the next heartbeat.
UPDATE goals SET resume_at = CURRENT_TIMESTAMP
    WHERE status = 'active' AND question = '' AND last_check_status IN ('', 'ok');
