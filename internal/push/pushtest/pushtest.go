// Package pushtest opens a throwaway database with just the columns of the
// core tables that push.SQLStore reads. For tests and the demo only.
package pushtest

import (
	"database/sql"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const core = `
CREATE TABLE users (
    id INTEGER PRIMARY KEY, name_key TEXT NOT NULL UNIQUE, lang TEXT NOT NULL DEFAULT '',
    banned INTEGER NOT NULL DEFAULT 0, banned_until INTEGER
);
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER, deleted INTEGER NOT NULL DEFAULT 0);
`

// Open creates a database in dir and runs schema after the core tables.
func Open(dir, schema string) (*sql.DB, error) {
	q := url.Values{"_pragma": {"busy_timeout(10000)", "journal_mode(WAL)", "foreign_keys(ON)"}, "_txlock": {"immediate"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(dir, "push.db"), RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(core + schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
