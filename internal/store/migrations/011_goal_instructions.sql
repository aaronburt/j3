-- A goal's card shows one short sentence (objective); the longer working
-- instructions its check-ins follow are kept here, off screen.
ALTER TABLE goals ADD COLUMN instructions TEXT NOT NULL DEFAULT '';
-- Goals saved before this have their on-screen text tidied once by core. What
-- they held before is kept in original_json.
ALTER TABLE goals ADD COLUMN needs_tidy INTEGER NOT NULL DEFAULT 0;
ALTER TABLE goals ADD COLUMN original_json TEXT NOT NULL DEFAULT '';
UPDATE goals SET needs_tidy = 1;
