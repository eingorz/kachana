package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/media"
)

type File struct {
	ID            int64
	Key           string
	Mime          string
	ThumbMime     string
	Size          int64
	Width, Height int
	Missing       bool
}

func (s *Store) path(key string, thumb bool) string {
	if thumb {
		key += ".thumb"
	}
	return filepath.Join(s.uploads, key[:2], key)
}

// writeFile puts the image on disk under a random key. The key says nothing
// about who uploaded it or what the file was called.
func (s *Store) writeFile(im *media.Image) (string, error) {
	key := auth.Token()
	if err := os.MkdirAll(filepath.Dir(s.path(key, false)), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(s.path(key, false), im.Full.Data, 0o600); err != nil {
		s.removeFiles(key)
		return "", err
	}
	if err := os.WriteFile(s.path(key, true), im.Thumb.Data, 0o600); err != nil {
		s.removeFiles(key)
		return "", err
	}
	return key, nil
}

func (s *Store) removeFiles(keys ...string) {
	for _, k := range keys {
		os.Remove(s.path(k, false))
		os.Remove(s.path(k, true))
	}
}

func insertFile(ctx context.Context, tx *sql.Tx, key string, im *media.Image) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO files (key, mime, thumb_mime, size, width, height)
		VALUES (?, ?, ?, ?, ?, ?)`, key, im.Full.Mime, im.Thumb.Mime, len(im.Full.Data), im.Full.Width, im.Full.Height)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// deleteFileRows removes rows and returns the keys to unlink after commit.
func deleteFileRows(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "DELETE FROM files WHERE "+where+" RETURNING key", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// OpenFile returns an uploaded file and its content type.
func (s *Store) OpenFile(ctx context.Context, key string, thumb bool) (*os.File, string, error) {
	var mime, thumbMime string
	err := s.db.QueryRowContext(ctx, "SELECT mime, thumb_mime FROM files WHERE key = ? AND missing = 0", key).Scan(&mime, &thumbMime)
	if err != nil {
		return nil, "", notFound(err)
	}
	if thumb {
		mime = thumbMime
	}
	f, err := os.Open(s.path(key, thumb))
	if os.IsNotExist(err) {
		err = ErrNotFound
	}
	return f, mime, err
}
