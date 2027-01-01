package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// schema010 is the version of the database in release 0.1.0.
const schema010 = 9

// dump returns every row of the tables that exist in both versions.
func dump(t *testing.T, db *sql.DB, tables []string) string {
	t.Helper()
	var b strings.Builder
	for _, table := range tables {
		rows, err := db.Query("SELECT * FROM " + table + " ORDER BY 1, 2")
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			row := make([]any, len(cols))
			for i := range row {
				row[i] = new(any)
			}
			if err := rows.Scan(row...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprint(&b, table)
			for i := range row {
				fmt.Fprintf(&b, " %s=%v", cols[i], *row[i].(*any))
			}
			b.WriteByte('\n')
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}

func TestUpgradeFrom010KeepsData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "uploads"), 0o700); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", filepath.Join(dir, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	old.SetMaxOpenConns(1)
	run := func(q string) {
		t.Helper()
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	names, _ := migrations.ReadDir("migrations")
	for _, n := range names[:schema010] {
		b, err := migrations.ReadFile("migrations/" + n.Name())
		if err != nil {
			t.Fatal(err)
		}
		run(string(b))
	}
	run(fmt.Sprintf("PRAGMA user_version = %d", schema010))
	run(`INSERT INTO settings VALUES ('reactions_seeded', '1'), ('reactions_redrawn', '1');
		UPDATE settings SET value = 'Kvákal' WHERE key = 'name';
		INSERT INTO invites (id, token, created_at, max_uses) VALUES (1, 'pozvanka', 1, 5);
		INSERT INTO users (id, name, name_key, role, created_at, invite_id) VALUES (1, 'sef', 'sef', 'admin', 1, NULL), (2, 'pepa', 'pepa', 'user', 2, 1);
		INSERT INTO categories VALUES (1, 'K', 0);
		INSERT INTO boards (id, slug, name, category_id) VALUES (1, 'b', 'Cokoliv', 1);
		BEGIN;
		INSERT INTO posts (id, thread_id, user_id, anon_number, body, created_at) VALUES (7, 7, 2, 1, 'anonymně', 3), (9, 7, 1, NULL, '>>7', 4);
		INSERT INTO threads (id, board_id, created_at, bumped_at) VALUES (7, 1, 3, 4);
		COMMIT;
		INSERT INTO thread_anons VALUES (7, 2, 1);
		INSERT INTO post_refs VALUES (9, 7);`)
	rows, err := old.Query("SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	rows.Close()
	before := dump(t, old, tables)
	old.Close()

	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if after := dump(t, st.db, tables); after != before || !strings.Contains(after, "anonymně") {
		t.Errorf("data changed:\n%s\n---\n%s", before, after)
	}
	ctx := context.Background()
	if err := st.Report(ctx, 7, 1, "proč ne"); err != nil {
		t.Fatal(err)
	}
	if n, err := st.OpenReports(ctx); n != 1 || err != nil {
		t.Error(n, err)
	}
	if err := st.SetLocked(By(ctx, &User{ID: 1, Role: RoleAdmin}), 7, true); err != nil {
		t.Fatal(err)
	}
	if l, err := st.Log(ctx, 10, 0); err != nil || len(l) != 1 || l[0].About != "7" || l[0].By != "sef" {
		t.Error(l, err)
	}
}

func TestReportsOnceAndClosing(t *testing.T) {
	t.Parallel()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	u1, _ := st.Setup(ctx, "sef", "", Settings{})
	invite, _ := st.NewInvite(ctx, u1, time.Time{}, 0)
	u2, err := st.Register(ctx, invite, "pepa", "")
	if err != nil {
		t.Fatal(err)
	}
	cat, _ := st.SaveCategory(ctx, Category{Name: "K"})
	if _, err := st.SaveBoard(ctx, Board{Slug: "b", Name: "B", CategoryID: cat, ThreadLimit: 5}); err != nil {
		t.Fatal(err)
	}
	b, _ := st.Board(ctx, "b")
	id, err := st.CreateThread(ctx, b.ID, "", NewPost{UserID: u1, Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Report(ctx, id, u1, "první"); err != nil {
		t.Fatal(err)
	}
	if err := st.Report(ctx, id, u1, "znovu"); !errors.Is(err, ErrReported) {
		t.Error(err)
	}
	if err := st.Report(ctx, 999, u1, "x"); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	seen, err := st.Reported(ctx, 10)
	if err != nil || len(seen) != 1 || len(seen[0].Reports) != 1 {
		t.Fatal(seen, err)
	}
	// One that arrives after the page was opened stays open.
	if err := st.Report(ctx, id, u2, "druhé"); err != nil {
		t.Fatal(err)
	}
	if err := st.CloseReports(ctx, id, seen[0].Reports[0].ID); err != nil {
		t.Fatal(err)
	}
	if seen, err = st.Reported(ctx, 10); err != nil || len(seen) != 1 || len(seen[0].Reports) != 1 || seen[0].Reports[0].Reason != "druhé" {
		t.Fatal(seen, err)
	}
	if err := st.Report(ctx, id, u1, "po zavření"); !errors.Is(err, ErrReported) {
		t.Error(err)
	}
}
