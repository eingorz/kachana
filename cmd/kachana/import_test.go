package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/store"
)

const dump = "../../internal/bordimport/testdata/mysqldump.sql"

func czech(k string) string { return map[string]string{"LANG": "cs_CZ"}[k] }

const imported = "files WHERE missing = 0 AND id NOT IN (SELECT file_id FROM reactions)"

// contents describes everything an import can change.
func contents(t *testing.T, dir string) string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var b strings.Builder
	for _, table := range []string{"categories", "boards", "users", "threads", "posts", "files", imported, "post_refs", "import_log"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s: %d\n", table, n)
	}
	n := 0
	filepath.WalkDir(filepath.Join(dir, "uploads"), func(_ string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			n++
		}
		return nil
	})
	var own int // the default reactions, two files each
	if err := db.QueryRow("SELECT count(*) FROM reactions").Scan(&own); err != nil || own == 0 {
		t.Fatalf("%d reactions, %v", own, err)
	}
	fmt.Fprintf(&b, "on disk: %d\n", n-2*own)
	return b.String()
}

func TestImportCommand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir, uploads := t.TempDir(), t.TempDir()
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 300, 200)))
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(uploads, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("111111111111.png", pic.Bytes())                          // an avatar
	write("0a1b2c3d4e5f.png", pic.Bytes()[:60])                     // looks like a picture, cannot be decoded
	write("aabbccddeeff.webm", []byte("\x1a\x45\xdf\xa3 no video")) // not supported yet

	call := func(want int, args ...string) string {
		t.Helper()
		var out, errOut output
		if code := run(ctx, append([]string{"import"}, args...), czech, &out, &errOut); code != want {
			t.Fatalf("%q: exit code %d, want %d\n%s%s", args, code, want, out.String(), errOut.String())
		}
		return out.String() + errOut.String()
	}
	has := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("missing %q in\n%s", w, got)
			}
		}
	}

	// Without an instance only a dry run works, and it creates nothing.
	missing := filepath.Join(dir, "neni")
	has(call(1, dump, "--data", missing), "založ si účet")
	has(call(0, dump, "--data", missing, "--dry-run"), "nanečisto", "7 / 6 / 0")
	if _, err := os.Stat(missing); err == nil {
		t.Error("the dry run created a data directory")
	}

	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := st.Settings(ctx)
	admin, err := st.Setup(ctx, "kačer", "x", settings)
	if err != nil {
		t.Fatal(err)
	}
	empty := contents(t, dir)

	// A collision prints the summary and the error, and writes nothing.
	has(call(1, "--uploads", uploads, dump, "--data="+dir), "Uživatelé", "Kolize jmen: Kačer", "Nic se nezapsalo")
	has(call(1, dump, "--data", dir, "--dry-run"), "Kolize jmen", "Kačer")
	call(0, dump, "--data", dir, "--dry-run", "--rename", "Kačer=Kačer2")
	if got := contents(t, dir); got != empty {
		t.Errorf("something was written:\n%s", got)
	}

	before := time.Now().Unix()
	has(call(0, dump, "--data", dir, "--uploads="+uploads, "--link", "Kačer=kačer"), "Import hotový", "0a1b2c3d4e5f.png")
	first := contents(t, dir)
	has(first, "users: 4", "threads: 2", "posts: 6", "\non disk: 0\n")
	has(call(0, dump, "--data", dir, "--uploads", uploads), "7 / 0 / 6")
	if got := contents(t, dir); got != first {
		t.Errorf("the second import changed something:\n%s\nbefore:\n%s", got, first)
	}

	// The picture turns up later.
	write("0a1b2c3d4e5f.png", pic.Bytes())
	call(0, dump, "--data", dir, "--uploads", uploads)
	has(contents(t, dir), imported+": 1", "on disk: 2")

	p, err := st.Post(ctx, 1)
	if err != nil || p.UserID != admin || p.File == nil || p.File.Missing || p.File.Width != 300 {
		t.Errorf("post 1: %+v, %v", p, err)
	}
	if f, mime, err := st.OpenFile(ctx, p.File.Key, true); err != nil || !strings.HasPrefix(mime, "image/") {
		t.Errorf("thumbnail: %s, %v", mime, err)
	} else {
		f.Close()
	}
	// This account wrote nothing signed, so BORD does not say when it began.
	users, err := st.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recent := 0
	for _, u := range users {
		if u.ID != admin && u.CreatedAt.Unix() >= before {
			recent++
		}
		if u.CreatedAt.Unix() <= 0 {
			t.Errorf("%s was created at %s", u.Name, u.CreatedAt)
		}
	}
	if recent != 1 {
		t.Errorf("%d accounts with the current time", recent)
	}
	st.Close()

	// Under another name the account is new and keeps its avatar.
	other := t.TempDir()
	if st, err = store.Open(other); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Setup(ctx, "KAČER", "x", settings); err != nil {
		t.Fatal(err)
	}
	call(0, dump, "--data", other, "--uploads", uploads, "--rename", "#1=Kačer2")
	u, err := st.UserByName(ctx, "kačer2")
	if err != nil || u.AvatarKey == "" || u.Role != store.RoleAdmin || u.PasswordHash != "" {
		t.Errorf("renamed account: %+v, %v", u, err)
	}

	for _, args := range [][]string{{}, {dump, dump}, {dump, "--rename", "x"}, {dump, "--link"}, {dump, "--link=a=b", "--link=a=c"},
		{dump, "--dry-run=no"}, {dump, "--neco"}, {"neni.sql", "--data", dir}} {
		call(1, args...)
	}
}
