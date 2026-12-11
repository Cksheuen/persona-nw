-- Optional end of a timed to-do's calendar block (owner calendar request 5).
-- NULL for an instant due and for date-only to-dos; the ledger validates that a set end is not before due_at.
ALTER TABLE todos ADD COLUMN IF NOT EXISTS end_at timestamptz;
