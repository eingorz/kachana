package store

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/media"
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

func testImage(t *testing.T) *media.Image {
	t.Helper()
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 9, 9)))
	im, err := media.Process(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return im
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
		if name, err := fileName(key, false); err == nil && key != linked {
			t.Errorf("%q became %q", key, name)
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

func TestCleanUploads(t *testing.T) {
	s, dir := testStore(t)
	ctx, im := t.Context(), testImage(t)
	admin, err := s.Setup(ctx, "sef", "x", Settings{Name: "x", AnonName: "y", VideoMB: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddBoards(ctx, []Category{{Name: "K", Boards: []Board{{Slug: "b", Name: "B", ThreadLimit: 9}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateThread(ctx, 1, "", NewPost{UserID: admin, Image: im}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAvatar(ctx, admin, im); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReaction(ctx, "nova", 9, im); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{BrandLogo, BrandMascot, "icon-192"} {
		if err := s.SetBrand(ctx, map[bool]string{true: BrandIcon, false: kind}[kind == "icon-192"], map[string]media.File{kind: im.Full}, Paint{}); err != nil {
			t.Fatal(err)
		}
	}
	up := filepath.Join(dir, "uploads")
	old := time.Now().Add(-2 * time.Hour)
	age := func() {
		filepath.WalkDir(up, func(p string, _ os.DirEntry, _ error) error { return os.Chtimes(p, old, old) })
	}
	list := func() map[string]bool {
		out := map[string]bool{}
		filepath.WalkDir(up, func(p string, e os.DirEntry, _ error) error {
			if !e.IsDir() {
				out[p] = true
			}
			return nil
		})
		return out
	}
	// What people added themselves is not ours to delete.
	os.WriteFile(filepath.Join(up, "poznamka.txt"), []byte("x"), 0o600)
	age()
	used := list()
	if n, err := s.CleanUploads(ctx); n != 0 || err != nil || len(list()) != len(used) {
		t.Fatalf("%d files in use removed, %v", n, err)
	}

	// A video or an image whose row never came, and one from this minute.
	lost, err := s.writeFile(upload{image: im})
	if err != nil {
		t.Fatal(err)
	}
	age()
	fresh, err := s.writeFile(upload{image: im})
	if err != nil {
		t.Fatal(err)
	}

	// A question the database does not answer deletes nothing.
	if _, err := s.db.Exec("ALTER TABLE files RENAME COLUMN key TO klic"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CleanUploads(ctx); err == nil || n != 0 || len(list()) != len(used)+4 {
		t.Errorf("without the table: %d removed, %v", n, err)
	}
	if _, err := s.db.Exec("ALTER TABLE files RENAME COLUMN klic TO key"); err != nil {
		t.Fatal(err)
	}

	if n, err := s.CleanUploads(ctx); n != 2 || err != nil {
		t.Errorf("%d removed, %v", n, err)
	}
	now := list()
	for p := range used {
		if !now[p] {
			t.Errorf("%s was in use", p)
		}
	}
	if now[s.path(lost, false)] || now[s.path(lost, true)] || !now[s.path(fresh, false)] || !now[s.path(fresh, true)] {
		t.Error("the wrong files went away")
	}
	for _, b := range []string{"logo", "mascot", "icon-192"} {
		if _, _, _, err := s.BrandFile(ctx, b); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}

	// Uploads next to a new database are somebody's data.
	for range 60 {
		if _, err := s.writeFile(upload{image: im}); err != nil {
			t.Fatal(err)
		}
	}
	age()
	before := len(list())
	if n, err := s.CleanUploads(ctx); !errors.Is(err, ErrManyOrphans) || n != 0 || len(list()) != before {
		t.Errorf("%d removed, %v", n, err)
	}
}
