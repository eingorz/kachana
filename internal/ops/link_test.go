package ops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The data belongs to the service and the commands run as root, so a link in
// the data must not lead them anywhere else.
func TestBackupDoesNotFollowLinks(t *testing.T) {
	t.Parallel()
	link := &Error{Key: "err.link"}

	l, other := instance(t, 2), instance(t, 3)
	foreign := filepath.Join(other.DataDir, dbName)
	before := tree(t, other.DataDir)
	check(t, os.Remove(filepath.Join(l.DataDir, dbName)))
	check(t, os.Symlink(foreign, filepath.Join(l.DataDir, dbName)))
	out := filepath.Join(t.TempDir(), "a.tar.gz")
	if _, err := Backup(t.Context(), l, BackupOptions{Output: out}); !errors.Is(err, link) {
		t.Errorf("database: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("an archive was written")
	}
	good, err := Backup(t.Context(), other, BackupOptions{})
	check(t, err)
	if _, err := Restore(t.Context(), l, RestoreOptions{Archive: good.Path}); !errors.Is(err, link) {
		t.Errorf("restore: %v", err)
	}
	if after := tree(t, other.DataDir); len(after) != len(before) || after[dbName] != before[dbName] {
		t.Error("the other database was touched")
	}
	noLeftovers(t, l.DataDir)

	l, outside := instance(t, 2), t.TempDir()
	check(t, os.Symlink(outside, filepath.Join(l.DataDir, backupsName)))
	if _, err := Backup(t.Context(), l, BackupOptions{}); !errors.Is(err, link) {
		t.Errorf("backups: %v", err)
	}
	if names, _ := os.ReadDir(outside); len(names) != 0 {
		t.Errorf("written outside: %v", names)
	}
	// A place the admin names is their choice.
	if _, err := Backup(t.Context(), l, BackupOptions{Output: filepath.Join(outside, "a.tar.gz")}); err != nil {
		t.Error(err)
	}
}

// Needs root, so scripts/test-install-real.sh runs it in a container.
func TestDatabaseIsOpenedByItsOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const uid = 12345
	secret := filepath.Join(t.TempDir(), "secret")
	check(t, os.WriteFile(secret, []byte("x"), 0o600))
	s := &site{uid: uid, gid: uid}
	can := func() bool { _, err := os.ReadFile(secret); return err == nil }
	check(t, s.asOwner(func() error {
		if os.Geteuid() != uid || os.Getegid() != uid || can() {
			t.Error("still root")
		}
		check(t, s.asRoot(func() error {
			if !can() {
				t.Error("root cannot read")
			}
			return nil
		}))
		if can() {
			t.Error("root again")
		}
		return nil
	}))
	if os.Geteuid() != 0 || os.Getegid() != 0 || !can() {
		t.Error("the rights did not come back")
	}

	// The whole way with data of another user.
	l := instance(t, 3)
	for dir := l.DataDir; dir != "/" && dir != os.TempDir(); dir = filepath.Dir(dir) {
		check(t, os.Chmod(dir, 0o711))
	}
	check(t, filepath.WalkDir(l.DataDir, func(p string, _ os.DirEntry, err error) error {
		return errors.Join(err, os.Lchown(p, uid, uid))
	}))
	r, err := Backup(t.Context(), l, BackupOptions{})
	check(t, err)
	_, err = Restore(t.Context(), l, RestoreOptions{Archive: r.Path})
	check(t, err)
	if n := len(notes(t, l.DataDir)); n != 3 {
		t.Errorf("%d notes", n)
	}
	noLeftovers(t, l.DataDir)
}
