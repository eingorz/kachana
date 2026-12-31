-- One row: the P-256 private key that identifies this instance to push services.
CREATE TABLE push_vapid (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    private_key BLOB NOT NULL
);

-- A subscription lives exactly as long as the login it was made in: logout,
-- ban and password change delete the session and take it along.
CREATE TABLE push_subscriptions (
    endpoint   TEXT PRIMARY KEY,
    session    TEXT NOT NULL UNIQUE REFERENCES sessions(token_hash) ON DELETE CASCADE,
    p256dh     BLOB NOT NULL,
    auth       BLOB NOT NULL,
    created_at INTEGER NOT NULL
);

-- No row means the defaults: replies and mentions on, new threads off.
CREATE TABLE push_prefs (
    user_id  INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    replies  INTEGER NOT NULL,
    mentions INTEGER NOT NULL,
    threads  INTEGER NOT NULL
);
