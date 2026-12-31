-- Length of a video in milliseconds, 0 for an image. A video without a preview
-- has an empty thumb_mime.
ALTER TABLE files ADD COLUMN duration INTEGER NOT NULL DEFAULT 0;
INSERT INTO settings (key, value) VALUES ('video_mb', '100');
