-- Times are unix seconds. Post numbers are global and never reused.

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
INSERT INTO settings (key, value) VALUES
    ('name', 'Kachana'),
    ('anon_name', 'Anonymní kachna'),
    ('accent', '#0e9f6e'),
    ('theme', 'system'),
    ('lang', 'cs'),
    ('rules', '');

-- Image or, later, video. A row with missing = 1 stands for a file that was
-- referenced by an import but not supplied.
CREATE TABLE files (
    id         INTEGER PRIMARY KEY,
    key        TEXT NOT NULL UNIQUE,
    mime       TEXT NOT NULL,
    thumb_mime TEXT NOT NULL,
    size       INTEGER NOT NULL,
    width      INTEGER NOT NULL,
    height     INTEGER NOT NULL,
    missing    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE invites (
    id         INTEGER PRIMARY KEY,
    token      TEXT NOT NULL UNIQUE,
    created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER,
    max_uses   INTEGER NOT NULL,
    uses       INTEGER NOT NULL DEFAULT 0,
    revoked    INTEGER NOT NULL DEFAULT 0
);

-- An empty password_hash means the account cannot log in until its owner
-- sets a password through a one-time link.
CREATE TABLE users (
    id             INTEGER PRIMARY KEY,
    name           TEXT NOT NULL,
    name_key       TEXT NOT NULL UNIQUE,
    password_hash  TEXT NOT NULL DEFAULT '',
    role           TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'mod', 'admin')),
    bio            TEXT NOT NULL DEFAULT '',
    avatar_file_id INTEGER REFERENCES files(id) ON DELETE SET NULL,
    accent         TEXT NOT NULL DEFAULT '',
    theme          TEXT NOT NULL DEFAULT '',
    lang           TEXT NOT NULL DEFAULT '',
    post_anon      INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    invite_id      INTEGER REFERENCES invites(id) ON DELETE SET NULL,
    banned         INTEGER NOT NULL DEFAULT 0,
    banned_until   INTEGER,
    ban_reason     TEXT NOT NULL DEFAULT ''
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE password_links (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);

CREATE TABLE categories (
    id       INTEGER PRIMARY KEY,
    name     TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE boards (
    id           INTEGER PRIMARY KEY,
    slug         TEXT NOT NULL UNIQUE,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    category_id  INTEGER NOT NULL REFERENCES categories(id),
    position     INTEGER NOT NULL DEFAULT 0,
    thread_limit INTEGER NOT NULL DEFAULT 100
);

-- A thread has the number of its first post.
CREATE TABLE threads (
    id          INTEGER PRIMARY KEY,
    board_id    INTEGER NOT NULL REFERENCES boards(id),
    subject     TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    bumped_at   INTEGER NOT NULL,
    locked      INTEGER NOT NULL DEFAULT 0,
    archived_at INTEGER
);
CREATE INDEX threads_board ON threads(board_id, archived_at, bumped_at);

-- anon_number is set exactly when the post is anonymous. user_id may be NULL
-- (import without a known author, or a post its author removed).
CREATE TABLE posts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id   INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
    user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    anon_number INTEGER,
    body        TEXT NOT NULL,
    file_id     INTEGER REFERENCES files(id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    deleted     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX posts_thread ON posts(thread_id, id);
CREATE INDEX posts_user ON posts(user_id, id);
CREATE INDEX posts_file ON posts(file_id);

-- The only link between a person and their anonymous number in one thread.
CREATE TABLE thread_anons (
    thread_id INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    number    INTEGER NOT NULL,
    PRIMARY KEY (thread_id, user_id),
    UNIQUE (thread_id, number)
) WITHOUT ROWID;

-- >>quotes. to_post has no foreign key: people quote numbers that are gone.
CREATE TABLE post_refs (
    from_post INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    to_post   INTEGER NOT NULL,
    PRIMARY KEY (from_post, to_post)
) WITHOUT ROWID;
CREATE INDEX post_refs_to ON post_refs(to_post);
