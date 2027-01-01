-- Who made the link, so that it can go away with the role. NULL is a link from
-- before this change.
ALTER TABLE password_links ADD COLUMN created_by INTEGER REFERENCES users(id) ON DELETE CASCADE;
