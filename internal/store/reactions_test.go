package store

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eingorz/kachana/internal/media"
)

func sticker(t *testing.T, file string) *media.Image {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	f := media.File{Data: b, Mime: "image/png", Width: 128, Height: 128}
	return &media.Image{Full: f, Thumb: f}
}

func (s *Store) reactionImages(t *testing.T) map[string][]byte {
	t.Helper()
	list, err := s.Reactions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, r := range list {
		for _, thumb := range []bool{false, true} {
			f, mime, err := s.OpenFile(context.Background(), r.Key, thumb)
			if err != nil || mime != "image/png" {
				t.Fatalf("%s: %v %s", r.Name, err, mime)
			}
			if out[r.Name], err = io.ReadAll(f); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
	return out
}

// An instance from before the new drawings gets them in place of the old ones,
// but only where the admin has changed nothing.
// path is the place of a file on the disk.
func (s *Store) path(key string, thumb bool) string {
	name, _ := fileName(key, thumb)
	return filepath.Join(s.uploads.Name(), name)
}

func TestOldReactionsAreRedrawn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	open := func() *Store {
		t.Helper()
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	exec := func(s *Store, q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	// Back to what the previous version left behind.
	s := open()
	list, err := s.Reactions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		exec(s, "DELETE FROM reactions WHERE id = ?", r.ID)
		exec(s, "DELETE FROM files WHERE key = ?", r.Key)
		s.removeFiles(r.Key)
	}
	exec(s, "DELETE FROM settings WHERE key = 'reactions_redrawn'")
	olds, _ := filepath.Glob("testdata/old_reactions/*.png")
	if len(olds) != len(oldReactions) {
		t.Fatalf("%d old images, %d sums", len(olds), len(oldReactions))
	}
	name := func(file string) string {
		_, n, _ := strings.Cut(strings.TrimSuffix(filepath.Base(file), ".png"), "-")
		return n
	}
	for i, f := range olds {
		if err := s.AddReaction(ctx, name(f), i, sticker(t, f)); err != nil {
			t.Fatal(err)
		}
	}
	user, err := s.Setup(ctx, "sef", "x", Settings{})
	if err != nil {
		t.Fatal(err)
	}
	category, err := s.SaveCategory(ctx, Category{Name: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveBoard(ctx, Board{Slug: "b", Name: "b", CategoryID: category, ThreadLimit: 5}); err != nil {
		t.Fatal(err)
	}
	board, err := s.Board(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	post, err := s.CreateThread(ctx, board.ID, "", NewPost{UserID: user, Body: "text"})
	if err != nil {
		t.Fatal(err)
	}
	if list, err = s.Reactions(ctx); err != nil {
		t.Fatal(err)
	}
	id := map[string]Reaction{}
	for _, r := range list {
		id[r.Name] = r
		if err := s.React(ctx, post, user, r.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	// The admin replaced one image, renamed another reaction, moved and retired
	// a third one and added his own.
	own := sticker(t, "testdata/old_reactions/08-rizek.png")
	own.Full.Data = append(bytes.Clone(own.Full.Data), "vlastní"...)
	own.Thumb = own.Full
	if err := os.WriteFile(s.path(id["srdce"].Key, false), own.Full.Data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path(id["srdce"].Key, true), own.Full.Data, 0o600); err != nil {
		t.Fatal(err)
	}
	renamed := id["jo"]
	renamed.Name = "palec"
	moved := id["ne"]
	moved.Position, moved.Retired = 77, true
	for _, r := range []Reaction{renamed, moved} {
		if err := s.SaveReaction(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddReaction(ctx, "pero", 50, own); err != nil {
		t.Fatal(err)
	}
	before := s.reactionImages(t)
	s.Close()

	s = open()
	after := s.reactionImages(t)
	if len(after) != len(before) {
		t.Errorf("%d reactions, there were %d", len(after), len(before))
	}
	for n := range before {
		changed := !bytes.Equal(before[n], after[n])
		keep := n == "srdce" || n == "palec" || n == "pero"
		if changed == keep {
			t.Errorf("%s: changed %v", n, changed)
		}
		if im, _ := defaultReaction(n); !keep && (im == nil || !bytes.Equal(after[n], im.Full.Data)) {
			t.Errorf("%s is not the new drawing", n)
		}
	}
	counts, err := s.PostReactions(ctx, user, []int64{post})
	if err != nil {
		t.Fatal(err)
	}
	if len(counts[post]) != len(olds) {
		t.Errorf("%d reactions on the post, there were %d", len(counts[post]), len(olds))
	}
	for _, c := range counts[post] {
		if c.Count != 1 || !c.Mine {
			t.Errorf("%+v", c)
		}
		if c.ID == moved.ID && (c.Position != 77 || !c.Retired || c.Name != "ne") {
			t.Errorf("the changes of the admin are gone: %+v", c)
		}
	}
	if _, err := os.Stat(s.path(id["kachna"].Key, false)); !os.IsNotExist(err) {
		t.Error("the old file stays on disk")
	}
	list, _ = s.Reactions(ctx)
	s.Close()

	// Only once: what the admin does later is final, even with an old image.
	s = open()
	defer s.Close()
	again, _ := s.Reactions(ctx)
	for i := range list {
		if list[i] != again[i] {
			t.Errorf("%+v changed to %+v", list[i], again[i])
		}
	}
}

func TestNewInstanceGetsNewReactions(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	images := s.reactionImages(t)
	for n := range oldReactions {
		if images[n] == nil {
			t.Errorf("%s is missing", n)
		}
	}
	if len(images) != len(oldReactions) {
		t.Errorf("%d reactions", len(images))
	}
	old, _ := filepath.Glob("testdata/old_reactions/*.png")
	for _, f := range old {
		b, _ := os.ReadFile(f)
		for n, im := range images {
			if bytes.Equal(b, im) {
				t.Errorf("%s is an old image", n)
			}
		}
	}
}
