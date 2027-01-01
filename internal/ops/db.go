package ops

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"

	"modernc.org/sqlite"
)

func openDB(path, busyTimeout string) (*sql.DB, error) {
	q := url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(" + busyTimeout + ")"}}
	return sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
}

func isBusy(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	code := e.Code() & 0xff
	return code == 5 || code == 6 // SQLITE_BUSY, SQLITE_LOCKED
}

// snapshot writes a consistent copy of a live database to dst. While writers
// are held back it also calls during, so that what it captures belongs to the
// same moment as the copy.
func snapshot(ctx context.Context, src, dst string, during func() error) error {
	db, err := openDB(src, "30000")
	if err != nil {
		return err
	}
	defer db.Close()
	guard, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer guard.Close()
	if _, err := guard.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer guard.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if err := during(); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", dst)
	return err
}

// checkDB runs SQLite's own integrity check and returns the schema version.
func checkDB(ctx context.Context, path string) (int, error) {
	db, err := openDB(path, "0")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&res); err != nil {
		return 0, &Error{Key: "err.db", Err: err}
	}
	if res != "ok" {
		return 0, &Error{Key: "err.db", Err: errors.New(res)}
	}
	var v int
	return v, db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
}

// checkStopped fails when another process has the database open. Leaving WAL
// mode needs an exclusive lock, which SQLite refuses in that case.
func (s *site) checkStopped(ctx context.Context) error {
	if ok, err := s.hasDB(); !ok || err != nil {
		return err
	}
	return s.asOwner(func() error { return s.tryLock(ctx) })
}

func (s *site) tryLock(ctx context.Context) error {
	db, err := openDB(filepath.Join(s.DataDir, dbName), "500")
	if err != nil {
		return err
	}
	defer db.Close()
	var mode string
	err = db.QueryRowContext(ctx, "PRAGMA journal_mode = DELETE").Scan(&mode)
	if isBusy(err) || err == nil && mode == "wal" {
		return ErrRunning
	}
	// Any other failure means a damaged database, a good reason to restore.
	return ctx.Err()
}
