package bordimport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// sqlTarget is the pattern for the real adapter in internal/store. Only the
// file handling is simplified: the core has to decode files with media and
// remove the ones already on disk when Update fails.
type sqlTarget struct{ db *sql.DB }

// importLog goes to the next migration of the core. Rows outlive the posts, so
// that a repeated import does not bring a deleted post back.
const importLog = `CREATE TABLE import_log (
    kind TEXT NOT NULL,
    key  TEXT NOT NULL,
    id   INTEGER NOT NULL,
    PRIMARY KEY (kind, key)
) WITHOUT ROWID;`

func (t sqlTarget) tx(ctx context.Context, fn func(*sqlTx) error) error {
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&sqlTx{tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (t sqlTarget) View(ctx context.Context, fn func(Reader) error) error {
	return t.tx(ctx, func(tx *sqlTx) error { return fn(tx) })
}

func (t sqlTarget) Update(ctx context.Context, fn func(Tx) error) error {
	return t.tx(ctx, func(tx *sqlTx) error { return fn(tx) })
}

type sqlTx struct{ tx *sql.Tx }

func (t *sqlTx) find(ctx context.Context, q string, args ...any) (id int64, ok bool, err error) {
	err = t.tx.QueryRowContext(ctx, q, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (t *sqlTx) exec(ctx context.Context, q string, args ...any) (int64, error) {
	res, err := t.tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func null(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (t *sqlTx) Lookup(ctx context.Context, kind Kind, key string) (int64, bool, error) {
	q := "SELECT id FROM import_log WHERE kind = ? AND key = ?"
	switch kind {
	case KindCategory:
		q += " AND id IN (SELECT id FROM categories)"
	case KindBoard:
		q += " AND id IN (SELECT id FROM boards)"
	}
	return t.find(ctx, q, string(kind), key)
}

func (t *sqlTx) Remember(ctx context.Context, kind Kind, key string, id int64) error {
	_, err := t.exec(ctx, "INSERT INTO import_log (kind, key, id) VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET id = excluded.id", string(kind), key, id)
	return err
}

func (t *sqlTx) CategoryByName(ctx context.Context, name string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM categories WHERE name = ? ORDER BY id LIMIT 1", name)
}

func (t *sqlTx) BoardBySlug(ctx context.Context, slug string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM boards WHERE slug = ?", slug)
}

func (t *sqlTx) UserByName(ctx context.Context, name string) (int64, bool, error) {
	return t.find(ctx, "SELECT id FROM users WHERE name_key = ?", strings.ToLower(name))
}

func (t *sqlTx) PostExists(ctx context.Context, n int64) (bool, error) {
	_, ok, err := t.find(ctx, "SELECT id FROM posts WHERE id = ?", n)
	return ok, err
}

func (t *sqlTx) AddCategory(ctx context.Context, c Category) (int64, error) {
	return t.exec(ctx, "INSERT INTO categories (name, position) VALUES (?, ?)", c.Name, c.Position)
}

func (t *sqlTx) AddBoard(ctx context.Context, b Board, category int64) (int64, error) {
	return t.exec(ctx, "INSERT INTO boards (slug, name, category_id) VALUES (?, ?, ?)", b.Slug, b.Name, category)
}

func (t *sqlTx) AddUser(ctx context.Context, u User, avatar int64) (int64, error) {
	var created int64 // the core uses the current time when unknown
	if !u.CreatedAt.IsZero() {
		created = u.CreatedAt.Unix()
	}
	return t.exec(ctx, `INSERT INTO users (name, name_key, role, bio, avatar_file_id, post_anon, created_at, banned)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, u.Name, strings.ToLower(u.Name), string(u.Role), u.Bio, null(avatar), u.PostAnon, created, u.Banned)
}

func (t *sqlTx) AddThread(ctx context.Context, th Thread, board int64) error {
	_, err := t.exec(ctx, "INSERT INTO threads (id, board_id, created_at, bumped_at) VALUES (?, ?, ?, ?)",
		th.Number, board, th.CreatedAt.Unix(), th.BumpedAt.Unix())
	return err
}

// An anonymous post has both user_id and anon_number NULL: nobody knows the
// author, so no number may suggest which posts belong together.
func (t *sqlTx) AddPost(ctx context.Context, p Post, author, file int64) error {
	if _, err := t.exec(ctx, "INSERT INTO posts (id, thread_id, user_id, body, file_id, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		p.Number, p.Thread, null(author), p.Body, null(file), p.CreatedAt.Unix()); err != nil {
		return err
	}
	for _, r := range p.Refs {
		if _, err := t.exec(ctx, "INSERT INTO post_refs (from_post, to_post) VALUES (?, ?)", p.Number, r); err != nil {
			return err
		}
	}
	_, err := t.exec(ctx, "UPDATE threads SET bumped_at = max(bumped_at, ?) WHERE id = ?", p.CreatedAt.Unix(), p.Thread)
	return err
}

func (t *sqlTx) AddFile(ctx context.Context, f File) (int64, error) {
	size, mime := 0, ""
	if f.Open != nil {
		r, err := f.Open()
		if err != nil {
			return 0, err
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil {
			return 0, err
		}
		size, mime = len(b), "image/png"
	}
	return t.exec(ctx, `INSERT INTO files (key, mime, thumb_mime, size, width, height, missing)
		VALUES (lower(hex(randomblob(16))), ?, ?, ?, 0, 0, ?)`, mime, mime, size, f.Open == nil)
}

func (t *sqlTx) FillFile(ctx context.Context, id int64, f File) error {
	_, err := t.exec(ctx, "UPDATE files SET mime = 'image/png', thumb_mime = 'image/png', missing = 0 WHERE id = ? AND missing = 1", id)
	return err
}

func (t *sqlTx) ReservePosts(ctx context.Context, next int64) error {
	if _, err := t.exec(ctx, "INSERT INTO sqlite_sequence (name, seq) SELECT 'posts', 0 WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'posts')"); err != nil {
		return err
	}
	_, err := t.exec(ctx, "UPDATE sqlite_sequence SET seq = max(seq, ?) WHERE name = 'posts'", next-1)
	return err
}

// TestCoreSchema imports into the real schema of the core. Until both are in
// one branch, KACHANA_MIGRATIONS has to point to the migrations folder.
func TestCoreSchema(t *testing.T) {
	dir := os.Getenv("KACHANA_MIGRATIONS")
	if dir == "" {
		dir = "../store/migrations"
	}
	schemas, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(schemas) == 0 {
		t.Skip("the core is not in this branch, set KACHANA_MIGRATIONS")
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "k.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, f := range schemas {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(strings.Replace(importLog, "TABLE", "TABLE IF NOT EXISTS", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (name, name_key, role, created_at) VALUES ('Kačer', 'kačer', 'admin', 1)"); err != nil {
		t.Fatal(err)
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	counts := func() string {
		s := ""
		for _, table := range []string{"categories", "boards", "users", "threads", "posts", "files", "post_refs", "import_log"} {
			s += fmt.Sprintf("%s %d, ", table, count(table))
		}
		return s
	}
	ctx := context.Background()
	do := func(opt Options) (*Summary, error) {
		return Run(ctx, strings.NewReader(load(t, dumps[1])), sqlTarget{db}, opt)
	}

	empty := counts()
	if s, err := do(Options{}); err == nil || len(s.NameCollisions) != 1 {
		t.Fatalf("collision: %v", err)
	}
	link := map[string]string{"Kačer": "Kačer"}
	if _, err := do(Options{Link: link, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	equal(t, "after a collision and a dry run", counts(), empty)

	if _, err := do(Options{Link: link}); err != nil {
		t.Fatal(err)
	}
	first := counts()
	if count("posts") != 6 || count("users") != 4 || count("threads") != 2 {
		t.Error(first)
	}
	if _, err := do(Options{}); err != nil {
		t.Fatal(err)
	}
	equal(t, "after the second import", counts(), first)

	var name, hashes string
	if err := db.QueryRow("SELECT u.name FROM posts p JOIN users u ON u.id = p.user_id WHERE p.id = 1").Scan(&name); err != nil || name != "Kačer" {
		t.Errorf("post 1 by %q: %v", name, err)
	}
	if err := db.QueryRow("SELECT group_concat(password_hash, '') FROM users").Scan(&hashes); err != nil || hashes != "" {
		t.Errorf("password hashes %q: %v", hashes, err)
	}
	if n := count("posts WHERE id IN (2, 7) AND user_id IS NULL AND anon_number IS NULL"); n != 2 {
		t.Errorf("%d anonymous posts", n)
	}
	if n := count("pragma_foreign_key_check"); n != 0 {
		t.Errorf("%d broken foreign keys", n)
	}
	res, err := db.Exec("INSERT INTO posts (thread_id, body, created_at) VALUES (1, 'nový', 1)")
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := res.LastInsertId(); id != 12 {
		t.Errorf("next post got number %d", id)
	}
}
