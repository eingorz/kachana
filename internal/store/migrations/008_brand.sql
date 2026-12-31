-- What an admin uploaded to change the look: logo, mascot, icons of the app and
-- a stylesheet. They are small and are shown without a login, so they live
-- here and not among the uploads. No row means the default.
CREATE TABLE brand (
    name    TEXT PRIMARY KEY,
    version TEXT NOT NULL,
    mime    TEXT NOT NULL,
    width   INTEGER NOT NULL DEFAULT 0,
    height  INTEGER NOT NULL DEFAULT 0,
    outline INTEGER NOT NULL DEFAULT 0,
    data    BLOB NOT NULL
) WITHOUT ROWID;

-- setup is the step of the first setup to continue with, empty when it is done.
INSERT INTO settings (key, value) VALUES ('setup', ''), ('mascot_off', ''), ('css_off', '');
