-- The images people react with and write as :name:. A retired one cannot be
-- used for new reactions, the old ones stay.
CREATE TABLE reactions (
    id       INTEGER PRIMARY KEY,
    name     TEXT NOT NULL UNIQUE,
    file_id  INTEGER NOT NULL REFERENCES files(id),
    position INTEGER NOT NULL DEFAULT 0,
    retired  INTEGER NOT NULL DEFAULT 0
);

-- Who reacted is never shown to anybody, only counts and the viewer's own:
-- it would help to guess who wrote an anonymous post.
CREATE TABLE post_reactions (
    post_id     INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reaction_id INTEGER NOT NULL REFERENCES reactions(id),
    PRIMARY KEY (post_id, user_id, reaction_id)
) WITHOUT ROWID;
CREATE INDEX post_reactions_user ON post_reactions(user_id);
CREATE INDEX post_reactions_reaction ON post_reactions(reaction_id);
