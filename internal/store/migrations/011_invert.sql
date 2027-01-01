-- The theme in which a logo or a mascot has its colours turned over: '' for
-- none, 'dark' or 'light'. invert_chosen is 1 when the admin chose the theme, 0
-- when the picture did.
ALTER TABLE brand ADD COLUMN invert TEXT NOT NULL DEFAULT '';
ALTER TABLE brand ADD COLUMN invert_chosen INTEGER NOT NULL DEFAULT 0;
