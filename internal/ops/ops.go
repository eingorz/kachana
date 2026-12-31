package ops

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	dbName      = "kachana.db"
	configName  = "kachana.conf"
	backupsName = "backups"
	journalName = ".kachana-restore.json"
	tmpPrefix   = ".kachana-tmp-"
	asidePrefix = "before-restore-"
	stampFormat = "20060102-150405"
)

// Layout says where an instance keeps its data.
type Layout struct {
	// DataDir holds kachana.db and the directories listed in Dirs.
	DataDir string
	// Config is the config file. Empty means DataDir/kachana.conf.
	Config string
	// Dirs are the directories inside DataDir worth keeping. Empty means uploads.
	Dirs []string
}

func (l Layout) normal() (Layout, error) {
	var err error
	if l.DataDir, err = filepath.Abs(l.DataDir); err != nil {
		return l, err
	}
	if l.Config == "" {
		l.Config = filepath.Join(l.DataDir, configName)
	}
	if l.Config, err = filepath.Abs(l.Config); err != nil {
		return l, err
	}
	if len(l.Dirs) == 0 {
		l.Dirs = []string{"uploads"}
	}
	return l, nil
}

// site is an instance opened and locked for one operation. Files are reached
// through os.Root: when root runs a command, the data belongs to a less trusted
// user who must not be able to point it elsewhere with a symlink.
type site struct {
	Layout
	data, conf *os.Root // the same root when the config sits in the data directory
	lock       *os.File
	uid, gid   int // owner for new files, -1 when it cannot or need not be set
}

func openSite(l Layout, create bool) (*site, error) {
	l, err := l.normal()
	if err != nil {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(l.DataDir, 0o700); err != nil {
			return nil, err
		}
	}
	s := &site{Layout: l, uid: -1, gid: -1}
	if s.data, err = os.OpenRoot(l.DataDir); err != nil {
		return nil, err
	}
	s.conf = s.data
	if dir := filepath.Dir(l.Config); dir != l.DataDir {
		if s.conf, err = os.OpenRoot(dir); err != nil {
			s.data.Close()
			return nil, err
		}
	}
	if err := s.prepare(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *site) prepare() error {
	var err error
	if s.lock, err = s.data.Open("."); err != nil {
		return err
	}
	if err := syscall.Flock(int(s.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrBusy
		}
		return err
	}
	if os.Geteuid() == 0 {
		fi, err := s.lock.Stat()
		if err != nil {
			return err
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			s.uid, s.gid = int(st.Uid), int(st.Gid)
		}
	}
	if err := s.recover(); err != nil {
		return err
	}
	// Leftovers of an operation that was killed.
	for _, r := range s.roots() {
		names, err := readDir(r)
		if err != nil {
			return err
		}
		for _, e := range names {
			if strings.HasPrefix(e.Name(), tmpPrefix) {
				if err := r.RemoveAll(e.Name()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *site) roots() []*os.Root {
	if s.conf == s.data {
		return []*os.Root{s.data}
	}
	return []*os.Root{s.data, s.conf}
}

func (s *site) Close() {
	if s.lock != nil {
		s.lock.Close()
	}
	if s.conf != s.data {
		s.conf.Close()
	}
	s.data.Close()
}

// tmp makes a private working directory next to the data. Close removes it.
func (s *site) tmp(r *os.Root) (*tmpDir, error) {
	b := make([]byte, 8)
	rand.Read(b)
	name := tmpPrefix + hex.EncodeToString(b)
	if err := r.Mkdir(name, 0o700); err != nil {
		return nil, err
	}
	sub, err := r.OpenRoot(name)
	if err != nil {
		r.RemoveAll(name)
		return nil, err
	}
	return &tmpDir{Root: sub, parent: r, name: name}, nil
}

type tmpDir struct {
	*os.Root
	parent *os.Root
	name   string
}

func (t *tmpDir) Close() {
	t.Root.Close()
	t.parent.RemoveAll(t.name)
}

func (s *site) chown(r *os.Root, name string) error {
	if s.uid < 0 {
		return nil
	}
	return r.Lchown(name, s.uid, s.gid)
}

// mkdirAll creates name and its parents, all private and owned like the data.
func (s *site) mkdirAll(r *os.Root, name string) error {
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		err := r.Mkdir(name[:i], 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.chown(r, name[:i]); err != nil {
			return err
		}
	}
	return nil
}

func readDir(r *os.Root) ([]os.DirEntry, error) {
	d, err := r.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.ReadDir(-1)
}

func exists(r *os.Root, name string) (bool, error) {
	_, err := r.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// openRegular refuses symlinks, devices and pipes.
func openRegular(r *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = &fs.PathError{Op: "open", Path: name, Err: errors.New("not a regular file")}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

func readSmall(r *os.Root, name string) ([]byte, error) {
	f, _, err := openRegular(r, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

func stamp(t time.Time) string { return t.UTC().Format(stampFormat) }
