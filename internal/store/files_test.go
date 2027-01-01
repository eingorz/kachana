package store

import (
	"os"
	"path/filepath"
	"testing"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir
}

// A key from a foreign backup must not work as a path, neither for reading nor
// for deleting.
func TestKeysAreNotPaths(t *testing.T) {
	s, dir := testStore(t)
	secret := filepath.Join(dir, "tajne-mimo-uploads")
	write := func(p string) {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(secret)
	outside := filepath.Join(t.TempDir(), "cizi")
	write(outside)
	linked := "ab" + "cdefghijklmnopqrstuvwxyz012345"
	if err := os.MkdirAll(filepath.Join(dir, "uploads", "ab"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "uploads", "ab", linked)); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"..///////////tajne-mimo-uploads", "../tajne-mimo-uploads", ".", "", "a", linked,
		"ab/../../../../../../../../etc/p", "ab\x00defghijklmnopqrstuvwxyz0123456"} {
		if _, err := s.db.Exec("INSERT INTO files (key, mime, thumb_mime, size, width, height) VALUES (?, 'image/png', 'image/png', 1, 1, 1)", key); err != nil {
			t.Fatal(err)
		}
		for _, thumb := range []bool{false, true} {
			if f, _, err := s.OpenFile(t.Context(), key, thumb); err == nil {
				f.Close()
				t.Errorf("%q was opened", key)
			}
		}
		s.removeFiles(key)
	}
	for _, p := range []string{secret, outside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("deleted: %v", err)
		}
	}
}
