-- The day the user wants the goal reached by, as YYYY-MM-DD, "none" when they
-- said it has no end, or empty while nobody has said. deadline_why is a few
-- words on where the date comes from, such as "before summer".
ALTER TABLE goals ADD COLUMN deadline TEXT NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN deadline_why TEXT NOT NULL DEFAULT '';
-- The best answer so far, in one line and some detail, and when it last changed.
ALTER TABLE goals ADD COLUMN answer TEXT NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN answer_detail TEXT NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN answered_at DATETIME;
