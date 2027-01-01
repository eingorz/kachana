// Package store is the only place that talks to the database and the uploads
// directory.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/eingorz/kachana/internal/push"
	"github.com/eingorz/kachana/internal/video"
)

//go:embed migrations/*.sql
var migrations embed.FS

var (
	ErrNotFound  = errors.New("not found")
	ErrNameTaken = errors.New("name already taken")
	ErrInvite    = errors.New("invite is not valid")
	ErrClosed    = errors.New("thread does not accept replies")
	ErrNotEmpty  = errors.New("not empty")
	ErrStale     = errors.New("the order has changed meanwhile")
	ErrOrder     = errors.New("the order does not have the same items")
	ErrLastAdmin = errors.New("last admin")
	ErrSetupDone = errors.New("setup already done")
	ErrTooNew    = errors.New("database was created by a newer version")
)

// DatabaseName is the file in the data directory.
const DatabaseName = "kachana.db"

type Store struct {
	db      *sql.DB
	dir     string   // of the data
	uploads *os.Root // nothing in it leads outside
	Now     func() time.Time
	Free    func() (int64, error) // space on the disk with the uploads
}

// Open creates the data directory when needed and applies migrations.
func Open(dir string) (*Store, error) {
	uploads := filepath.Join(dir, "uploads")
	if err := os.MkdirAll(uploads, 0o700); err != nil {
		return nil, err
	}
	q := url.Values{
		"_pragma": {"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)"},
		"_txlock": {"immediate"},
	}
	path := filepath.Join(dir, DatabaseName)
	// Created up front so that the file never exists with wider permissions.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	root, err := os.OpenRoot(uploads)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, dir: dir, uploads: root, Now: time.Now, Free: func() (int64, error) { return freeSpace(uploads) }}
	err = s.migrate()
	if err == nil {
		err = s.seedReactions(context.Background())
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// SchemaVersion is the newest database schema this binary knows.
func SchemaVersion() int {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		panic(err) // the pattern is fixed
	}
	return len(names)
}

// Dirs are the directories in the data directory that belong to a backup.
// Avatars, attachments and the images of reactions are all in uploads; the key
// for push notifications is in the database.
var Dirs = []string{"uploads"}

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	var n int
	return s.db.QueryRowContext(ctx, "SELECT count(*) FROM settings").Scan(&n)
}

func (s *Store) Close() error { return errors.Join(s.db.Close(), s.uploads.Close()) }

// Push is the part of the store that notifications need.
func (s *Store) Push() push.Store {
	return &push.SQLStore{DB: s.db, Now: func() time.Time { return s.Now() }}
}

func (s *Store) now() int64 { return s.Now().Unix() }

func (s *Store) migrate() error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	return s.tx(context.Background(), func(tx *sql.Tx) error {
		var have int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&have); err != nil {
			return err
		}
		if have > len(names) {
			return ErrTooNew
		}
		for i := have; i < len(names); i++ {
			b, err := migrations.ReadFile(names[i])
			if err != nil {
				return err
			}
			if _, err := tx.Exec(string(b)); err != nil {
				return fmt.Errorf("%s: %w", names[i], err)
			}
			if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// must turns "no row changed" into ErrNotFound.
func must(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

func inList[T any](ids []T) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Unix()
}

func fromNull(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(n.Int64, 0)
}

// DefaultName is the name of an instance that nobody has renamed; the first
// migration sets it.
const DefaultName = "Kachana"

// Settings are the instance-wide options an admin can change.
type Settings struct {
	Name, AnonName, Accent, Theme, Lang, Rules string
	VideoMB                                    string // size limit of a video

	// SaveSettings leaves these alone, they have methods of their own.
	Brand     Brand
	Setup     string // step of the first setup to continue with, "" = done
	MascotOff bool
	LogoText  string // shown instead of the name on the main page
	LogoOn    bool   // LogoText is used; it stays written down when it is not
	CSSOff    bool
}

// MaxVideoMB is the highest limit an admin can choose.
const MaxVideoMB = 2000

// VideoBytes is VideoMB as a number of bytes.
func (st Settings) VideoBytes() int64 {
	n, err := strconv.ParseInt(st.VideoMB, 10, 64)
	if err != nil || n < 1 || n > MaxVideoMB {
		return video.DefaultMaxBytes
	}
	return n << 20
}

func (st *Settings) fields() map[string]*string {
	return map[string]*string{
		"name": &st.Name, "anon_name": &st.AnonName, "accent": &st.Accent,
		"theme": &st.Theme, "lang": &st.Lang, "rules": &st.Rules, "video_mb": &st.VideoMB,
	}
}

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	f := st.fields()
	rows, err := s.db.QueryContext(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return st, err
		}
		if p := f[k]; p != nil {
			*p = v
		}
		switch k {
		case "setup":
			st.Setup = v
		case "mascot_off":
			st.MascotOff = v != ""
		case "logo_text":
			st.LogoText = v
		case "logo_as_text":
			st.LogoOn = v != ""
		case "css_off":
			st.CSSOff = v != ""
		}
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	st.Brand, err = s.brand(ctx)
	return st, err
}

// saveSettings returns the keys whose value is different now.
func saveSettings(ctx context.Context, tx *sql.Tx, st Settings) (changed []string, err error) {
	f := st.fields()
	for _, k := range slices.Sorted(maps.Keys(f)) {
		res, err := tx.ExecContext(ctx, "UPDATE settings SET value = ?1 WHERE key = ?2 AND value <> ?1", *f[k], k)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, err
		} else if n > 0 {
			changed = append(changed, k)
		}
	}
	return changed, nil
}

func (s *Store) SaveSettings(ctx context.Context, st Settings) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		changed, err := saveSettings(ctx, tx, st)
		if err != nil || len(changed) == 0 {
			return err
		}
		// Only what was changed; the rules alone can be long.
		return s.record(ctx, tx, ActInstanceEdit, "", strings.Join(changed, " "), time.Time{})
	})
}

// MarkDemo records that the instance holds sample data; IsDemo reads it back.
func (s *Store) MarkDemo(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO settings (key, value) VALUES ('demo', '1')")
	return err
}

func (s *Store) IsDemo(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM settings WHERE key = 'demo'").Scan(&n)
	return n > 0, err
}
