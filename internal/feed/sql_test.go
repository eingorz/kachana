package feed

import (
	"database/sql"
	_ "embed"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// fallback has the parts of 001_init.sql the feed needs, until the real file
// is in the same branch.
const fallback = `
CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL, name_key TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL);
CREATE TABLE categories (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE boards (id INTEGER PRIMARY KEY, slug TEXT NOT NULL, name TEXT NOT NULL, category_id INTEGER NOT NULL);
CREATE TABLE threads (id INTEGER PRIMARY KEY, board_id INTEGER NOT NULL, created_at INTEGER NOT NULL, bumped_at INTEGER NOT NULL);
CREATE TABLE posts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    thread_id   INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
    user_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
    body        TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    deleted     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX posts_thread ON posts(thread_id, id);`

func openDB(t testing.TB) SQL {
	t.Helper()
	init, err := os.ReadFile("../store/migrations/001_init.sql")
	if p := os.Getenv("KACHANA_SCHEMA"); p != "" {
		init, err = os.ReadFile(p)
	}
	if err != nil {
		init = []byte(fallback)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_pragma=synchronous(OFF)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	must(t, db, string(init))
	must(t, db, schema)
	must(t, db, `INSERT INTO users (id, name, name_key, created_at) VALUES (1, 'a', 'a', 0), (2, 'b', 'b', 0);
		INSERT INTO categories (id, name) VALUES (1, 'c');
		INSERT INTO boards (id, slug, name, category_id) VALUES (1, 'b', 'b', 1)`)
	return SQL{db}
}

func must(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%v in %.80s", err, q)
	}
}

// load copies the reference data; user 2 has seen other posts.
func load(t testing.TB, q SQL, m *memory) {
	t.Helper()
	tx, err := q.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(s string, args ...any) {
		if _, err := tx.Exec(s, args...); err != nil {
			t.Fatal(err)
		}
	}
	bySeen := make([]int64, m.marks+1)
	for _, p := range m.posts {
		if p.Post == p.Thread {
			exec("INSERT INTO threads (id, board_id, created_at, bumped_at) VALUES (?, 1, 0, 0)", p.Post)
		}
		exec("INSERT INTO posts (id, thread_id, body, created_at, deleted) VALUES (?, ?, 'x', 0, ?)", p.Post, p.Thread, p.deleted)
		bySeen[p.seen] = p.Post
	}
	for i, p := range bySeen[1:] {
		exec("INSERT INTO seen (id, user_id, post_id) VALUES (?, 1, ?)", i+1, p)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLMatchesReference(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, 1, 2, 50, 600, 2500} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			t.Parallel()
			m := random(rand.New(rand.NewPCG(10, uint64(n))), n, 0.4, 0.1)
			q := openDB(t)
			load(t, q, m)
			a, b := "", ""
			for i := range 40 {
				x, y := get(t, m, a, 11, 17), get(t, q, b, 11, 17)
				if !reflect.DeepEqual(x, y) {
					t.Fatalf("n=%d page %d:\n%v\n%v", n, i, x, y)
				}
				a, b = x.Next, y.Next
				if n == 0 {
					continue
				}
				var ids []int64
				for _, it := range x.Items {
					ids = append(ids, it.Post)
					m.mark(it)
				}
				if err := q.MarkSeen(ctx, 1, append(ids, 999999)); err != nil {
					t.Fatal(err)
				}
				must(t, q.DB, "INSERT INTO posts (thread_id, body, created_at) VALUES (1, 'x', 0)")
				m.add(1)
				if i%3 == 0 { // also a thread that joins in the next pass
					id := m.add(0)
					must(t, q.DB, "INSERT INTO threads (id, board_id, created_at, bumped_at) VALUES (?, 1, 0, 0)", id)
					must(t, q.DB, "INSERT INTO posts (id, thread_id, body, created_at) VALUES (?, ?, 'x', 0)", id, id)
				}
			}
		})
	}
}

func TestMarkSeenIsPerUser(t *testing.T) {
	t.Parallel()
	m := random(rand.New(rand.NewPCG(12, 12)), 120, 0, 0)
	n := m.visible()
	q := openDB(t)
	load(t, q, m)
	first := get(t, q, "", 1, 1).Items[0]
	for range 2 {
		if err := q.MarkSeen(ctx, 1, []int64{first.Post}); err != nil {
			t.Fatal(err)
		}
	}
	for user, last := range map[int64]bool{1: true, 2: false} {
		p, err := Get(ctx, q, user, "", 1, n)
		if err != nil || (p.Items[n-1] == first) != last {
			t.Errorf("user %d: %v %v", user, err, p.Items)
		}
	}
}

func TestHundredThousand(t *testing.T) {
	t.Parallel() // timings are only logged
	q := openDB(t)
	must(t, q.DB, `INSERT INTO threads (id, board_id, created_at, bumped_at)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 20 FROM n WHERE i < 99981) SELECT i, 1, i, i FROM n`)
	must(t, q.DB, `INSERT INTO posts (id, thread_id, body, created_at, deleted)
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
		SELECT i, CASE WHEN i % 20 = 1 THEN i WHEN i % 3 = 0 THEN max(1, (i - 1) / 20 - i % 97) * 20 + 1 ELSE (i - 1) / 20 * 20 + 1 END,
			printf('%.*c', 50 + i % 400, 'x'), i, i % 50 = 0 FROM n`)

	for name, x := range map[string]struct {
		query string
		args  []any
	}{
		"older": {olderQuery, []any{1, 0, 99000, 100000, 0, bucketSize, 82}},
		"seen":  {seenQuery, []any{1, 0, 100000, 0, bucketSize, 82}},
	} {
		plan := ""
		rows, err := q.DB.Query("EXPLAIN QUERY PLAN "+x.query, x.args...)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var a, b, c int
			var s string
			if err := rows.Scan(&a, &b, &c, &s); err != nil {
				t.Fatal(err)
			}
			plan += s + "\n"
		}
		rows.Close()
		if !strings.Contains(plan, "COVERING INDEX posts_feed (<expr>>? AND <expr><?)") || strings.Contains(plan, "TEMP B-TREE") || strings.Contains(plan, "SCAN") {
			t.Errorf("%s:\n%s", name, plan)
		}
	}

	measure := func(name string) {
		start := time.Now()
		p := get(t, q, "", 1, 20)
		open := time.Since(start)
		var worst, sum time.Duration
		seen := map[int64]bool{}
		for range 50 {
			for _, it := range p.Items {
				if seen[it.Post] {
					t.Fatalf("%s: post %d repeats", name, it.Post)
				}
				seen[it.Post] = true
			}
			start = time.Now()
			p = get(t, q, p.Next, 1, 20)
			d := time.Since(start)
			sum += d
			worst = max(worst, d)
		}
		t.Logf("%-28s first page %v, next average %v, worst %v, cursor %d B", name, open, sum/50, worst, len(p.Next))
	}
	measure("nothing seen")
	must(t, q.DB, "INSERT INTO seen (user_id, post_id) SELECT 1, id FROM posts WHERE id % 100 > 0")
	measure("99 % seen")
	must(t, q.DB, "INSERT OR IGNORE INTO seen (user_id, post_id) SELECT 1, id FROM posts")
	measure("all seen")
}
