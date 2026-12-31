-- Grows with every visible change of the thread, so an open page can tell
-- whether it is up to date.
ALTER TABLE threads ADD COLUMN rev INTEGER NOT NULL DEFAULT 0;
