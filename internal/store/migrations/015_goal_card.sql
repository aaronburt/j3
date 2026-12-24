-- The card in the goal's chat that asks its open question; empty when the
-- question is only text.
ALTER TABLE goals ADD COLUMN card_id TEXT NOT NULL DEFAULT '';
