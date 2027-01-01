package ops

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLastBackup(t *testing.T) {
	dir := t.TempDir()
	if at, _, err := LastBackup(dir); err != nil || !at.IsZero() {
		t.Error(at, err)
	}
	backups := filepath.Join(dir, backupsName)
	check(t, os.Mkdir(backups, 0o700))
	for name, text := range map[string]string{
		"kachana-20260102-030405.tar.gz":       "abc",
		"before-update-20260203-040506.tar.gz": "abcde",
		"kachana-20260304-050607.tar.gz":       "", // being written
		"kachana-20260304-050607.tar.gz.part":  "x",
		"poznamky.tar.gz":                      "x",
	} {
		check(t, os.WriteFile(filepath.Join(backups, name), []byte(text), 0o600))
	}
	at, size, err := LastBackup(dir)
	if err != nil || size != 5 || !at.Equal(time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)) {
		t.Error(at, size, err)
	}
}
