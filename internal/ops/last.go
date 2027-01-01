package ops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LastBackup finds the newest finished backup in the data directory: when it
// was made and its size. The zero time means that there is none; one saved
// elsewhere cannot be known.
func LastBackup(dataDir string) (at time.Time, size int64, err error) {
	entries, err := os.ReadDir(filepath.Join(dataDir, backupsName))
	if errors.Is(err, fs.ErrNotExist) {
		return at, 0, nil
	}
	if err != nil {
		return at, 0, err
	}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".tar.gz")
		if !ok || !e.Type().IsRegular() || len(name) < len(stampFormat) {
			continue
		}
		t, err := time.Parse(stampFormat, name[len(name)-len(stampFormat):])
		if err != nil || !t.After(at) {
			continue
		}
		// The name is taken by an empty file until the archive is complete.
		if fi, err := e.Info(); err == nil && fi.Size() > 0 {
			at, size = t, fi.Size()
		}
	}
	return at, size, nil
}
