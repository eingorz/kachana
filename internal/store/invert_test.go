package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

// A logo from 0.3.1, whose newest migration was the tenth, stays as it was.
func TestBrandFromBeforeInversion(t *testing.T) {
	const schema = 10
	ctx, dir := context.Background(), t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	names, _ := migrations.ReadDir("migrations")
	for _, n := range names[:schema] {
		b, err := migrations.ReadFile("migrations/" + n.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(b)); err != nil {
			t.Fatal(n.Name(), err)
		}
	}
	if _, err := old.Exec(fmt.Sprintf(`PRAGMA user_version = %d;
		INSERT INTO brand (name, version, mime, width, height, outline, data) VALUES
		('logo', 'aaa', 'image/png', 30, 20, 0, 'logo data'), ('mascot', 'bbb', 'image/png', 10, 20, 1, 'mascot data')`, schema)); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Brand{Logo: Asset{"aaa", 30, 20, Paint{}}, Mascot: Asset{"bbb", 10, 20, Paint{Outline: true}}}); st.Brand != want {
		t.Errorf("%+v", st.Brand)
	}
	if data, mime, _, err := s.BrandFile(ctx, "logo"); err != nil || string(data) != "logo data" || mime != "image/png" {
		t.Errorf("%q %s %v", data, mime, err)
	}
}
