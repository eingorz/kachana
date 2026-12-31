-- Applied by internal/store/migrations/007_feed.sql. seen.id only grows, which lets a feed ask
-- what was seen when it was opened without comparing clocks.
CREATE TABLE seen (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    post_id INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    UNIQUE (user_id, post_id)
);
CREATE INDEX seen_post ON seen(post_id);

-- Random order. The expression has to match feed.Key and the queries exactly.
CREATE INDEX posts_feed ON posts(id * 2654435761 % 4294967296, thread_id) WHERE deleted = 0;
