-- What an import from BORD has already brought. Rows outlive the posts, so
-- that a repeated import does not bring a deleted post back.
CREATE TABLE import_log (
    kind TEXT NOT NULL,
    key  TEXT NOT NULL,
    id   INTEGER NOT NULL,
    PRIMARY KEY (kind, key)
) WITHOUT ROWID;
