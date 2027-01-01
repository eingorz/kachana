package ops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type BackupOptions struct {
	// Output is the file to create. Empty means a dated file in DataDir/backups.
	Output  string
	Version string // recorded in the manifest
}

type BackupResult struct {
	Path     string
	Size     int64
	Manifest *Manifest
	// Skipped are entries of the data directory that are not in the backup.
	Skipped []string
}

// Backup saves the database, uploads and config into one archive. The server
// may keep running; writes wait while the database is being copied.
func Backup(ctx context.Context, l Layout, o BackupOptions) (*BackupResult, error) {
	s, err := openSite(l, false)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.backup(ctx, o, "kachana-")
}

func (s *site) backup(ctx context.Context, o BackupOptions, prefix string) (*BackupResult, error) {
	if ok, err := s.hasDB(); err != nil {
		return nil, err
	} else if !ok {
		return nil, &Error{Key: "err.nodata", Args: []any{s.DataDir}}
	}
	now := time.Now().UTC()
	res := &BackupResult{Path: o.Output}
	own := o.Output == ""
	if own {
		if err := s.mkdirAll(s.data, backupsName); err != nil {
			return nil, err
		}
		res.Path = filepath.Join(s.DataDir, backupsName, prefix+stamp(now)+".tar.gz")
	}
	dir, err := s.outputDir(res.Path, own)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := filepath.Base(res.Path)

	tmp, err := s.tmp(s.data)
	if err != nil {
		return nil, err
	}
	defer tmp.Close()
	snap := filepath.Join(s.DataDir, tmp.name, dbName)
	schema := 0
	err = s.asOwner(func() error {
		err := snapshot(ctx, filepath.Join(s.DataDir, dbName), snap, func() error {
			return s.asRoot(func() error {
				for _, d := range s.Dirs {
					skipped, err := s.linkTree(ctx, tmp, d)
					if err != nil {
						return err
					}
					res.Skipped = append(res.Skipped, skipped...)
				}
				return nil
			})
		})
		if err == nil {
			schema, err = checkDB(ctx, snap)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	conf, err := readSmall(s.conf, filepath.Base(s.Config))
	hasConf := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// Creating the final name first makes sure nothing gets overwritten.
	hold, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	hold.Close()
	part := name + ".part"
	done := false
	defer func() {
		if !done {
			dir.Remove(part)
			dir.Remove(name)
		}
	}()
	out, err := dir.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if own && s.uid >= 0 {
		if err := out.Chown(s.uid, s.gid); err != nil {
			return nil, err
		}
	}

	a := newArchiveWriter(out, Manifest{Format: manifestFormat, App: "kachana", Version: o.Version, Created: now, Schema: schema})
	addFile := func(name string) error { // in the working directory
		f, fi, err := openRegular(tmp.Root, name)
		if err != nil {
			return err
		}
		defer f.Close()
		return a.add(ctx, name, fi.Size(), fi.ModTime(), f)
	}
	if err := addFile(dbName); err != nil {
		return nil, err
	}
	if hasConf {
		if err := a.add(ctx, configName, int64(len(conf)), now, strings.NewReader(string(conf))); err != nil {
			return nil, err
		}
	}
	for _, d := range s.Dirs {
		err := fs.WalkDir(tmp.FS(), d, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			return addFile(p)
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if err := a.finish(); err != nil {
		return nil, err
	}
	if err := errors.Join(out.Sync(), out.Close()); err != nil {
		return nil, err
	}
	// Read it back: a backup that cannot be read is worse than an error now.
	written, _, err := openRegular(dir, part)
	if err != nil {
		return nil, err
	}
	res.Manifest, err = verify(ctx, s.Layout, written)
	written.Close()
	if err != nil {
		return nil, err
	}
	if err := dir.Rename(part, name); err != nil {
		return nil, err
	}
	done = true
	if d, err := dir.Open("."); err == nil {
		d.Sync()
		d.Close()
	}
	if fi, err := dir.Lstat(name); err == nil {
		res.Size = fi.Size()
	}
	more, err := s.unknown()
	res.Skipped = append(res.Skipped, more...)
	return res, err
}

// outputDir opens the directory for the archive. The one in the data belongs to
// the service, so it must really be there and not lead elsewhere.
func (s *site) outputDir(file string, own bool) (*os.Root, error) {
	if !own {
		return os.OpenRoot(filepath.Dir(file))
	}
	fi, err := s.data.Lstat(backupsName)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, &Error{Key: "err.link", Args: []any{filepath.Join(s.DataDir, backupsName)}}
	}
	return s.data.OpenRoot(backupsName)
}

// linkTree mirrors one data directory with hard links, or copies where the
// file system has none. It returns what is not a regular file.
func (s *site) linkTree(ctx context.Context, to *tmpDir, dir string) (skipped []string, err error) {
	err = fs.WalkDir(s.data.FS(), dir, func(p string, e fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil // deleted meanwhile; no row names it any more
		case err != nil:
			return err
		case e.IsDir():
			return to.Mkdir(p, 0o700)
		case !e.Type().IsRegular():
			skipped = append(skipped, p)
			return nil
		}
		if s.data.Link(p, filepath.Join(to.name, p)) == nil {
			return nil
		}
		in, _, err := openRegular(s.data, p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		defer in.Close()
		out, err := to.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		return errors.Join(err, out.Close())
	})
	return skipped, err
}

// unknown lists what is in the data directory but not in a backup.
func (s *site) unknown() ([]string, error) {
	names, err := readDir(s.data)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range names {
		n := e.Name()
		switch {
		case n == dbName, n == dbName+"-wal", n == dbName+"-shm", n == backupsName, n == journalName,
			n == filepath.Base(s.Config) && s.conf == s.data, slices.Contains(s.Dirs, n),
			strings.HasPrefix(n, tmpPrefix), strings.HasPrefix(n, asidePrefix):
		default:
			out = append(out, n)
		}
	}
	return out, nil
}
