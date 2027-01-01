package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/video"
)

// ErrNoThumb means a video that came without a preview.
var ErrNoThumb = errors.New("no preview")

// ErrNoSpace means that files have to wait until the admin makes room.
var ErrNoSpace = errors.New("the disk is almost full")

// reserve is the free space uploads never touch. The database needs it, and so
// do texts, logins and a backup of a small instance.
const reserve = 200 << 20

// Room returns ErrNoSpace when n more bytes would not leave enough free space.
func (s *Store) Room(n int64) error {
	free, err := s.Free()
	if err == nil && free < n+reserve {
		return ErrNoSpace
	}
	return nil // also where the space cannot be found out
}

func freeSpace(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(min(uint64(st.Bavail), 1<<40)) * int64(st.Bsize), nil
}

type File struct {
	ID            int64
	Key           string
	Mime          string
	ThumbMime     string
	Size          int64
	Width, Height int
	Duration      time.Duration // 0 for an image
	Missing       bool
}

func (f File) IsVideo() bool { return strings.HasPrefix(f.Mime, "video/") }

// upload is a checked file on its way to disk.
type upload struct {
	image *media.Image // the whole file, or the preview of a video (may be nil)
	video *video.Video
}

const thumbSuffix = ".thumb"

var validKey = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// fileName is where a file is below the uploads. Keys are random, but the
// database may come from a foreign backup, so none is trusted as a path.
func fileName(key string, thumb bool) (string, error) {
	if !validKey.MatchString(key) {
		return "", ErrNotFound
	}
	name := key[:2] + "/" + key
	if thumb {
		name += thumbSuffix
	}
	return name, nil
}

// TempFile returns a private file for an upload that has not been checked yet.
// It has no name, so the original, with its location and all, is gone the
// moment it is closed, even by a crash. The prefix is one that backups skip and
// clean up (see tmpPrefix in internal/ops).
func (s *Store) TempFile() (*os.File, error) {
	f, err := os.CreateTemp(s.dir, ".kachana-tmp-upload-")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil && !os.IsNotExist(err) {
		f.Close()
		return nil, err
	}
	return f, nil
}

// writeFile puts the file on disk under a random key. The key says nothing
// about who uploaded it or what the file was called.
func (s *Store) writeFile(u upload) (key string, err error) {
	key = auth.Token()
	defer func() {
		if err != nil {
			s.removeFiles(key)
		}
	}()
	name, err := fileName(key, false)
	if err != nil {
		return "", err
	}
	if err := s.uploads.MkdirAll(key[:2], 0o700); err != nil {
		return "", err
	}
	if u.video == nil {
		err = s.uploads.WriteFile(name, u.image.Full.Data, 0o600)
	} else {
		err = s.writeVideo(name, u.video)
	}
	if err == nil && u.image != nil {
		err = s.uploads.WriteFile(name+thumbSuffix, u.image.Thumb.Data, 0o600)
	}
	return key, err
}

// writeVideo stores the cleaned file, never the original.
func (s *Store) writeVideo(name string, v *video.Video) error {
	f, err := s.uploads.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = v.WriteTo(f)
	return errors.Join(err, f.Close())
}

func (s *Store) removeFiles(keys ...string) {
	for _, k := range keys {
		if name, err := fileName(k, false); err == nil {
			s.uploads.Remove(name)
			s.uploads.Remove(name + thumbSuffix)
		}
	}
}

// columns are mime, thumb_mime, size, width, height and duration.
func (u upload) columns() []any {
	thumb := ""
	if u.image != nil {
		thumb = u.image.Thumb.Mime
	}
	if v := u.video; v != nil {
		// Never 0, which would mean an image.
		return []any{v.Mime, thumb, v.Size(), v.Width, v.Height, max(1, v.Duration.Milliseconds())}
	}
	im := u.image.Full
	return []any{im.Mime, thumb, len(im.Data), im.Width, im.Height, 0}
}

func insertFile(ctx context.Context, tx *sql.Tx, key string, u upload) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO files (key, mime, thumb_mime, size, width, height, duration)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, append([]any{key}, u.columns()...)...)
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

// OpenFile returns an uploaded file and its content type, or ErrNoThumb.
func (s *Store) OpenFile(ctx context.Context, key string, thumb bool) (*os.File, string, error) {
	var mime, thumbMime string
	name, err := fileName(key, thumb)
	if err != nil {
		return nil, "", err
	}
	err = s.db.QueryRowContext(ctx, "SELECT mime, thumb_mime FROM files WHERE key = ? AND missing = 0", key).Scan(&mime, &thumbMime)
	if err != nil {
		return nil, "", notFound(err)
	}
	if thumb {
		if mime = thumbMime; mime == "" {
			return nil, "", ErrNoThumb
		}
	}
	f, err := s.uploads.Open(name)
	if os.IsNotExist(err) {
		err = ErrNotFound
	}
	return f, mime, err
}
