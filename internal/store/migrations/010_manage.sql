-- What people reported to the moderators. One person reports a post once, also
-- after the report was closed. post_id has no foreign key: when the post goes
-- away, its reports are closed and lose the reason, but still count.
CREATE TABLE reports (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    post_id    INTEGER NOT NULL,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reason     TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    closed_at  INTEGER,
    UNIQUE (post_id, user_id)
);
CREATE INDEX reports_open ON reports(post_id) WHERE closed_at IS NULL;

-- What moderators and admins did, for admins only. about and note are plain
-- text, so a row outlives what it speaks of. Never a password, a token, or the
-- author of an anonymous post.
CREATE TABLE mod_log (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at INTEGER NOT NULL,
    user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
    action     TEXT NOT NULL,
    about      TEXT NOT NULL DEFAULT '',
    note       TEXT NOT NULL DEFAULT '',
    until      INTEGER
);
