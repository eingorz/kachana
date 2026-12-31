package ops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// server opens the database the way the real server does.
func server(t *testing.T, dir string) *sql.DB {
	t.Helper()
	check(t, os.MkdirAll(filepath.Join(dir, "uploads"), 0o700))
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, dbName)+
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	check(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, file TEXT NOT NULL)")
	check(t, err)
	return db
}

func addNote(dir string, db *sql.DB) error {
	b := make([]byte, 2000)
	rand.Read(b)
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:])
	sub := filepath.Join(dir, "uploads", name[:2])
	if err := os.MkdirAll(sub, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sub, name), b, 0o600); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO notes (file) VALUES (?)", name)
	return err
}

// instance makes a stopped instance with some notes and a config.
func instance(t *testing.T, notes int) Layout {
	t.Helper()
	dir := t.TempDir()
	db := server(t, dir)
	for range notes {
		check(t, addNote(dir, db))
	}
	check(t, db.Close())
	check(t, os.WriteFile(filepath.Join(dir, configName), []byte("port = 8420\n"), 0o600))
	return Layout{DataDir: dir}
}

// tree reads everything that matters below dir.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	check(t, filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if e.IsDir() {
			if rel == backupsName || strings.HasPrefix(rel, asidePrefix) {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(p)
		out[rel] = string(b)
		return err
	}))
	return out
}

// notes returns the stored notes after checking the file of each of them.
func notes(t *testing.T, dir string) []string {
	t.Helper()
	db, err := openDB(filepath.Join(dir, dbName), "1000")
	check(t, err)
	defer db.Close()
	rows, err := db.Query("SELECT file FROM notes ORDER BY id")
	check(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		check(t, rows.Scan(&name))
		b, err := os.ReadFile(filepath.Join(dir, "uploads", name[:2], name))
		check(t, err)
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != name {
			t.Fatalf("file %s is damaged", name)
		}
		out = append(out, name)
	}
	check(t, rows.Err())
	return out
}

func noLeftovers(t *testing.T, dir string) {
	t.Helper()
	for _, pat := range []string{tmpPrefix + "*", journalName, "backups/*.part"} {
		if m, _ := filepath.Glob(filepath.Join(dir, pat)); len(m) > 0 {
			t.Errorf("left behind: %v", m)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := instance(t, 20)
	mod := time.Unix(1700000000, 0)
	some := notes(t, l.DataDir)[0]
	check(t, os.Chtimes(filepath.Join(l.DataDir, "uploads", some[:2], some), mod, mod))
	want := notes(t, l.DataDir)
	b, err := Backup(ctx, l, BackupOptions{Version: "1.0.0"})
	check(t, err)
	fi, err := os.Stat(b.Path)
	check(t, err)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("backup has mode %v", fi.Mode())
	}
	if len(b.Skipped) > 0 {
		t.Errorf("skipped %v", b.Skipped)
	}

	// Onto an empty machine.
	fresh := Layout{DataDir: filepath.Join(t.TempDir(), "new")}
	r, err := Restore(ctx, fresh, RestoreOptions{Archive: b.Path})
	check(t, err)
	if r.Aside != "" || r.Manifest.Version != "1.0.0" {
		t.Errorf("unexpected result %+v", r)
	}
	if got := notes(t, fresh.DataDir); !slices.Equal(got, want) {
		t.Error("restored notes differ")
	}
	old, now := tree(t, l.DataDir), tree(t, fresh.DataDir)
	delete(old, dbName)
	delete(now, dbName)
	if !maps.Equal(old, now) {
		t.Error("restored files differ")
	}
	fi, err = os.Stat(filepath.Join(fresh.DataDir, "uploads", some[:2], some))
	check(t, err)
	if !fi.ModTime().Equal(mod) || fi.Mode().Perm() != 0o600 {
		t.Errorf("file has time %v and mode %v", fi.ModTime(), fi.Mode())
	}

	// Over newer data, which has to stay available.
	db := server(t, l.DataDir)
	check(t, addNote(l.DataDir, db))
	check(t, db.Close())
	newer := notes(t, l.DataDir)
	r, err = Restore(ctx, l, RestoreOptions{Archive: b.Path})
	check(t, err)
	if !slices.Equal(notes(t, l.DataDir), want) || !slices.Equal(notes(t, r.Aside), newer) {
		t.Error("restore or the data set aside is wrong")
	}
	noLeftovers(t, l.DataDir)
	noLeftovers(t, fresh.DataDir)
}

// Posts are written and deleted during backups. Every backup must hold exactly
// the files its database names.
func TestBackupUnderLoad(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db := server(t, dir)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	fail := make(chan error, 8)
	for range 4 {
		wg.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				// A breath, or the data grows faster than it can be backed up and
				// the test fills the disk. Still dozens of writes during every backup.
				case <-time.After(2 * time.Millisecond):
				}
				if err := addNote(dir, db); err != nil {
					fail <- err
					return
				}
				if i%3 != 0 {
					continue
				}
				var name string
				if err := db.QueryRow("DELETE FROM notes WHERE id = (SELECT max(id) FROM notes) RETURNING file").Scan(&name); err != nil {
					fail <- err
					return
				}
				os.Remove(filepath.Join(dir, "uploads", name[:2], name))
			}
		})
	}
	last := 0
	for i := range 8 {
		time.Sleep(50 * time.Millisecond)
		out := filepath.Join(t.TempDir(), "b.tar.gz")
		_, err := Backup(context.Background(), Layout{DataDir: dir}, BackupOptions{Output: out})
		check(t, err)
		to := filepath.Join(t.TempDir(), "restored")
		_, err = Restore(context.Background(), Layout{DataDir: to}, RestoreOptions{Archive: out})
		check(t, err)
		n := len(notes(t, to))
		if n <= last {
			t.Errorf("backup %d has %d notes, the one before had %d", i, n, last)
		}
		last = n
	}
	t.Logf("%d notes in the last backup", last)
	close(stop)
	wg.Wait()
	select {
	case err := <-fail:
		t.Fatal(err)
	default:
	}
}

func TestRestoreNeedsStoppedServer(t *testing.T) {
	t.Parallel()
	l := instance(t, 1)
	b, err := Backup(context.Background(), l, BackupOptions{})
	check(t, err)
	db := server(t, l.DataDir)
	check(t, addNote(l.DataDir, db))
	if _, err := Restore(context.Background(), l, RestoreOptions{Archive: b.Path}); !errors.Is(err, ErrRunning) {
		t.Fatalf("got %v", err)
	}
	check(t, addNote(l.DataDir, db)) // the server is not disturbed
	check(t, db.Close())
	if n := len(notes(t, l.DataDir)); n != 3 {
		t.Errorf("%d notes", n)
	}
}

func TestOneOperationAtATime(t *testing.T) {
	t.Parallel()
	l := instance(t, 1)
	s, err := openSite(l, false)
	check(t, err)
	defer s.Close()
	if _, err := Backup(context.Background(), l, BackupOptions{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
}

func TestBackupRefusesToOverwrite(t *testing.T) {
	t.Parallel()
	l := instance(t, 1)
	out := filepath.Join(t.TempDir(), "mine")
	check(t, os.WriteFile(out, []byte("keep"), 0o600))
	if _, err := Backup(context.Background(), l, BackupOptions{Output: out}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(out); string(b) != "keep" {
		t.Error("the file was overwritten")
	}
}

func TestBackupSkipsSymlinks(t *testing.T) {
	t.Parallel()
	l := instance(t, 1)
	secret := filepath.Join(t.TempDir(), "secret")
	check(t, os.WriteFile(secret, []byte("x"), 0o600))
	check(t, os.Symlink(secret, filepath.Join(l.DataDir, "uploads", "link")))
	check(t, os.WriteFile(filepath.Join(l.DataDir, "extra"), nil, 0o600))
	b, err := Backup(context.Background(), l, BackupOptions{})
	check(t, err)
	if !slices.Equal(b.Skipped, []string{"uploads/link", "extra"}) || b.Manifest.has("uploads/link") {
		t.Errorf("skipped %v", b.Skipped)
	}
}

type tarEntry struct {
	tar.Header
	body string
}

func craft(t *testing.T, fix func(*Manifest), entries ...tarEntry) string {
	t.Helper()
	man := Manifest{Format: 1, App: "kachana"}
	for _, e := range entries {
		sum := sha256.Sum256([]byte(e.body))
		man.Files = append(man.Files, Entry{e.Name, int64(len(e.body)), hex.EncodeToString(sum[:])})
	}
	if fix != nil {
		fix(&man)
	}
	mb, _ := json.Marshal(man)
	entries = append(entries, tarEntry{tar.Header{Name: manifestName}, string(mb)})
	path := filepath.Join(t.TempDir(), "crafted.tar.gz")
	f, err := os.Create(path)
	check(t, err)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := e.Header
		h.Size, h.Mode = int64(len(e.body)), 0o600
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		check(t, tw.WriteHeader(&h))
		_, err := tw.Write([]byte(e.body))
		check(t, err)
	}
	check(t, errors.Join(tw.Close(), gz.Close(), f.Close()))
	return path
}

func TestRestoreRefusesBadArchives(t *testing.T) {
	t.Parallel()
	l := instance(t, 3)
	good, err := Backup(context.Background(), l, BackupOptions{})
	check(t, err)
	raw, err := os.ReadFile(good.Path)
	check(t, err)
	dbBytes, err := os.ReadFile(filepath.Join(l.DataDir, dbName))
	check(t, err)
	db := tarEntry{tar.Header{Name: dbName}, string(dbBytes)}
	file := func(name string) tarEntry { return tarEntry{tar.Header{Name: name}, "x"} }
	save := func(b []byte) string {
		p := filepath.Join(t.TempDir(), "a")
		check(t, os.WriteFile(p, b, 0o600))
		return p
	}
	flipped := slices.Clone(raw)
	flipped[len(flipped)/2] ^= 0xff

	cases := map[string]string{
		"truncated":        save(raw[:len(raw)-20]),
		"flipped byte":     save(flipped),
		"empty":            save(nil),
		"not an archive":   save([]byte("hello")),
		"parent path":      craft(t, nil, db, file("../evil")),
		"nested parent":    craft(t, nil, db, file("uploads/../../evil")),
		"absolute path":    craft(t, nil, db, file("/tmp/evil")),
		"unknown file":     craft(t, nil, db, file("authorized_keys")),
		"backslash":        craft(t, nil, db, file(`uploads\..\evil`)),
		"twice":            craft(t, nil, db, file("uploads/a"), file("uploads/a")),
		"symlink":          craft(t, nil, db, tarEntry{Header: tar.Header{Name: "uploads/a", Typeflag: tar.TypeSymlink, Linkname: "/etc"}}),
		"hard link":        craft(t, nil, db, tarEntry{Header: tar.Header{Name: "uploads/a", Typeflag: tar.TypeLink, Linkname: dbName}}),
		"file as parent":   craft(t, nil, db, file("uploads/a"), file("uploads/a/b")),
		"no database":      craft(t, nil, file("uploads/a")),
		"broken database":  craft(t, nil, tarEntry{tar.Header{Name: dbName}, strings.Repeat("junk", 2000)}),
		"wrong checksum":   craft(t, func(m *Manifest) { m.Files[0].SHA256 = strings.Repeat("0", 64) }, db),
		"missing file":     craft(t, func(m *Manifest) { m.Files = append(m.Files, Entry{Path: "uploads/b"}) }, db),
		"unlisted file":    craft(t, func(m *Manifest) { m.Files = m.Files[:1] }, db, file("uploads/a")),
		"other program":    craft(t, func(m *Manifest) { m.App = "x" }, db),
		"newer format":     craft(t, func(m *Manifest) { m.Format = 2 }, db),
		"config elsewhere": craft(t, nil, db, tarEntry{tar.Header{Name: configName}, "data = /srv/other\n"}),
	}
	want := tree(t, l.DataDir)
	for name, archive := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Restore(context.Background(), l, RestoreOptions{Archive: archive}); err == nil {
				t.Fatal("accepted")
			}
			if !maps.Equal(tree(t, l.DataDir), want) {
				t.Error("the data changed")
			}
			if m, _ := filepath.Glob(filepath.Join(l.DataDir, asidePrefix+"*")); len(m) > 0 {
				t.Error("the data was set aside")
			}
			noLeftovers(t, l.DataDir)
		})
	}
	// The crafting itself is sound.
	if _, err := Restore(context.Background(), l, RestoreOptions{Archive: craft(t, nil, db, file("uploads/a"))}); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreOptions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := instance(t, 1)
	b, err := Backup(ctx, l, BackupOptions{})
	check(t, err)
	conf := filepath.Join(l.DataDir, configName)
	check(t, os.WriteFile(conf, []byte("port = 9000\n"), 0o600))
	_, err = Restore(ctx, l, RestoreOptions{Archive: b.Path, KeepConfig: true})
	check(t, err)
	if c, _ := os.ReadFile(conf); string(c) != "port = 9000\n" {
		t.Error("the config was replaced")
	}

	db := server(t, l.DataDir)
	_, err = db.Exec("PRAGMA user_version = 7")
	check(t, err)
	check(t, db.Close())
	b, err = Backup(ctx, l, BackupOptions{Output: filepath.Join(t.TempDir(), "b")})
	check(t, err)
	if b.Manifest.Schema != 7 {
		t.Errorf("schema %d", b.Manifest.Schema)
	}
	if _, err := Restore(ctx, l, RestoreOptions{Archive: b.Path, MaxSchema: 6}); !errors.Is(err, ErrTooNew) {
		t.Errorf("got %v", err)
	}
}

// The config may live outside the data directory.
func TestSeparateConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := instance(t, 2)
	l.Config = filepath.Join(t.TempDir(), configName)
	check(t, os.Remove(filepath.Join(l.DataDir, configName)))
	first := "port = 1\ndata = " + l.DataDir + "\n"
	check(t, os.WriteFile(l.Config, []byte(first), 0o600))
	b, err := Backup(ctx, l, BackupOptions{})
	check(t, err)
	check(t, os.WriteFile(l.Config, []byte("port = 2\n"), 0o600))
	_, err = Restore(ctx, l, RestoreOptions{Archive: b.Path})
	check(t, err)
	if c, _ := os.ReadFile(l.Config); string(c) != first {
		t.Errorf("config is %q", c)
	}
	noLeftovers(t, filepath.Dir(l.Config))
}

// A crash can stop the swap after any single step.
func TestRecover(t *testing.T) {
	t.Parallel()
	for step := range 7 {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			t.Parallel()
			l := instance(t, 3)
			want := tree(t, l.DataDir)
			p := func(s ...string) string { return filepath.Join(append([]string{l.DataDir}, s...)...) }
			s, err := openSite(l, false)
			check(t, err)
			aside := asidePrefix + "x"
			check(t, s.data.Mkdir(aside, 0o700))
			check(t, s.data.Mkdir(tmpPrefix+"x", 0o700))
			j := &journal{Aside: aside, Items: []item{
				{Name: dbName + "-wal"}, {Name: dbName, Existed: true}, {Name: "uploads", Existed: true},
				{Name: configName, Existed: true, Config: true},
			}}
			check(t, s.writeJournal(j))
			steps := []func() error{
				func() error { return os.Rename(p(dbName), p(aside, dbName)) },
				func() error { return os.Rename(p("uploads"), p(aside, "uploads")) },
				func() error { return os.Rename(p(configName), p(aside, configName)) },
				func() error { return os.WriteFile(p(dbName), []byte("new"), 0o600) },
				func() error { return os.WriteFile(p(dbName+"-wal"), []byte("new"), 0o600) },
				func() error {
					return errors.Join(os.Mkdir(p("uploads"), 0o700), os.WriteFile(p("uploads", "n"), nil, 0o600))
				},
			}
			for _, f := range steps[:step] {
				check(t, f())
			}
			s.Close()

			check(t, Recover(l))
			if !maps.Equal(tree(t, l.DataDir), want) {
				t.Error("the original data did not come back")
			}
			noLeftovers(t, l.DataDir)
			check(t, Recover(l))
		})
	}
}

func TestRecoverRefusesForeignJournal(t *testing.T) {
	t.Parallel()
	l := instance(t, 1)
	for _, s := range []string{
		`{"aside":"../x","items":[]}`, `{"aside":"before-restore-1","items":[{"name":"../../etc"}]}`, `{`,
	} {
		check(t, os.WriteFile(filepath.Join(l.DataDir, journalName), []byte(s), 0o600))
		if err := Recover(l); !errors.Is(err, &Error{Key: "err.journal"}) {
			t.Errorf("%s: got %v", s, err)
		}
	}
}
