package ops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type RestoreOptions struct {
	Archive string
	// KeepConfig leaves the current config file alone.
	KeepConfig bool
	// MaxSchema is the newest database schema this binary knows; 0 skips the check.
	MaxSchema int
	// Service, when set, is stopped for the swap and started again if it ran.
	Service Service
	Health  Health
}

type RestoreResult struct {
	Manifest *Manifest
	// Aside is the directory with the replaced data, "" when there was none.
	Aside string
}

// Restore replaces the data with a backup. The backup is fully checked first
// and the old data is moved aside, never deleted. If anything fails, including
// the start of the service, the old data comes back.
func Restore(ctx context.Context, l Layout, o RestoreOptions) (*RestoreResult, error) {
	s, err := openSite(l, true)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	st, err := s.stage(ctx, o)
	if err != nil {
		return nil, err
	}
	defer st.Close()

	wasActive := false
	if o.Service != nil {
		if wasActive, err = o.Service.Active(ctx); err != nil {
			return nil, err
		}
	}
	// From here on an interrupt must not leave the service down.
	always := context.WithoutCancel(ctx)
	restart := func(cause error) error {
		if !wasActive {
			return cause
		}
		if err := o.Service.Start(always); err != nil {
			return &Error{Key: "err.oldstart", Err: errors.Join(cause, err)}
		}
		return cause
	}
	if wasActive {
		if err := o.Service.Stop(ctx); err != nil {
			return nil, restart(err)
		}
	}
	if err := s.checkStopped(ctx); err != nil {
		return nil, restart(err)
	}
	j, err := s.swap(st)
	if err != nil {
		return nil, restart(err)
	}
	if wasActive {
		err := o.Service.Start(ctx)
		if err == nil {
			err = o.Health.wait(ctx, "")
		}
		if err != nil {
			err = &Error{Key: "err.restorestart", Err: withLogs(always, o.Service, err)}
			if serr := o.Service.Stop(always); serr != nil {
				return nil, errors.Join(err, serr)
			}
			if uerr := errors.Join(s.writeJournal(j), s.undo(j)); uerr != nil {
				return nil, errors.Join(err, uerr)
			}
			return nil, restart(err)
		}
	}
	res := &RestoreResult{Manifest: st.man}
	if slices.ContainsFunc(j.Items, func(it item) bool { return it.Existed }) {
		res.Aside = filepath.Join(s.DataDir, j.Aside)
	}
	return res, nil
}

// staged is a checked backup unpacked next to the data, ready to be moved in.
type staged struct {
	man        *Manifest
	data, conf *tmpDir // conf is nil when the config stays
}

func (st *staged) Close() {
	if st.conf != nil && st.conf != st.data {
		st.conf.Close()
	}
	st.data.Close()
}

func (s *site) stage(ctx context.Context, o RestoreOptions) (*staged, error) {
	tmp, err := s.tmp(s.data)
	if err != nil {
		return nil, err
	}
	st := &staged{data: tmp}
	if err := s.fillStage(ctx, st, o); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

func (s *site) fillStage(ctx context.Context, st *staged, o RestoreOptions) error {
	var err error
	if st.man, err = s.extract(ctx, o.Archive, st.data.Root); err != nil {
		return err
	}
	for _, d := range s.Dirs {
		if err := s.mkdirAll(st.data.Root, d); err != nil {
			return err
		}
	}
	schema := 0
	if err := s.asOwner(func() (err error) {
		schema, err = checkDB(ctx, filepath.Join(s.DataDir, st.data.name, dbName))
		return err
	}); err != nil {
		return err
	}
	if o.MaxSchema > 0 && schema > o.MaxSchema {
		return ErrTooNew
	}
	if o.KeepConfig || !st.man.has(configName) {
		return nil
	}
	conf, err := readSmall(st.data.Root, configName)
	if err != nil {
		return err
	}
	// A config that points to another data directory would hide what we restore.
	if dir := configData(conf, filepath.Dir(s.Config)); dir != s.DataDir {
		return &Error{Key: "err.confdata", Args: []any{dir, s.DataDir}}
	}
	if s.conf == s.data {
		st.conf = st.data
		return nil
	}
	if st.conf, err = s.tmp(s.conf); err != nil {
		return err
	}
	if err := st.conf.WriteFile(configName, conf, 0o600); err != nil {
		return err
	}
	return s.chown(st.conf.Root, configName)
}

// configData returns the data directory a config file selects.
func configData(conf []byte, dir string) string {
	data := dir
	sc := bufio.NewScanner(bytes.NewReader(conf))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok && strings.TrimSpace(k) == "data" {
			data = strings.Trim(strings.TrimSpace(v), `"`)
			if !filepath.IsAbs(data) {
				data = filepath.Join(dir, data)
			}
		}
	}
	return filepath.Clean(data)
}

// journal describes a swap. It is on disk only while files are being moved, so
// that a swap cut short by a crash can be undone.
type journal struct {
	Aside string `json:"aside"`
	Items []item `json:"items"`
}

type item struct {
	Config  bool   `json:"config,omitempty"`
	Name    string `json:"name"`
	Existed bool   `json:"existed"`
}

func (s *site) root(it item) *os.Root {
	if it.Config {
		return s.conf
	}
	return s.data
}

func (s *site) swap(st *staged) (*journal, error) {
	j := &journal{Aside: asidePrefix + stamp(time.Now())}
	for i := 2; ; i++ {
		used := false
		for _, r := range s.roots() {
			ok, err := exists(r, j.Aside)
			if err != nil {
				return nil, err
			}
			used = used || ok
		}
		if !used {
			break
		}
		j.Aside = asidePrefix + stamp(time.Now()) + "-" + string(rune('0'+i%10))
		if i > 9 {
			return nil, fs.ErrExist
		}
	}
	items := []item{{Name: dbName + "-wal"}, {Name: dbName + "-shm"}, {Name: dbName}}
	for _, d := range s.Dirs {
		items = append(items, item{Name: d})
	}
	if st.conf != nil {
		items = append(items, item{Config: true, Name: filepath.Base(s.Config)})
	}
	for _, it := range items {
		var err error
		if it.Existed, err = exists(s.root(it), it.Name); err != nil {
			return nil, err
		}
		if it.Existed {
			if err := s.mkdirAll(s.root(it), j.Aside); err != nil {
				return nil, err
			}
		}
		j.Items = append(j.Items, it)
	}
	if err := syncDisk(s.lock); err != nil {
		return nil, err
	}
	if err := s.writeJournal(j); err != nil {
		return nil, err
	}
	if err := s.move(st, j); err != nil {
		return nil, errors.Join(err, s.undo(j))
	}
	if err := errors.Join(syncDisk(s.lock), s.data.Remove(journalName)); err != nil {
		return nil, errors.Join(err, s.undo(j))
	}
	return j, nil
}

func (s *site) move(st *staged, j *journal) error {
	for _, it := range j.Items {
		if it.Existed {
			if err := s.root(it).Rename(it.Name, path.Join(j.Aside, it.Name)); err != nil {
				return err
			}
		}
	}
	for _, it := range j.Items {
		from, name := st.data, it.Name
		if it.Config {
			from, name = st.conf, configName
		}
		if ok, err := exists(from.Root, name); err != nil {
			return err
		} else if !ok {
			continue // -wal and -shm
		}
		if err := s.root(it).Rename(path.Join(from.name, name), it.Name); err != nil {
			return err
		}
	}
	return nil
}

func (s *site) writeJournal(j *journal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	const part = tmpPrefix + "journal" // renamed when complete, so it is never half written
	f, err := s.data.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close(), s.chown(s.data, part)); err == nil {
		err = s.data.Rename(part, journalName)
	}
	if err != nil {
		s.data.Remove(part)
		return err
	}
	return s.lock.Sync()
}

// undo puts the old files back. It can be repeated after being interrupted.
func (s *site) undo(j *journal) error {
	for _, it := range j.Items {
		r, old := s.root(it), path.Join(j.Aside, it.Name)
		if it.Existed {
			ok, err := exists(r, old)
			if err != nil {
				return err
			}
			if !ok {
				continue // never moved, or already back
			}
		}
		if err := r.RemoveAll(it.Name); err != nil {
			return err
		}
		if it.Existed {
			if err := r.Rename(old, it.Name); err != nil {
				return err
			}
		}
	}
	if err := syncDisk(s.lock); err != nil {
		return err
	}
	if err := s.data.Remove(journalName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, r := range s.roots() {
		r.Remove(j.Aside) // only goes away when empty
	}
	return nil
}

func (s *site) recover() error {
	b, err := readSmall(s.data, journalName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var j journal
	if err := json.Unmarshal(b, &j); err != nil {
		return &Error{Key: "err.journal", Args: []any{filepath.Join(s.DataDir, journalName)}, Err: err}
	}
	known := func(it item) bool {
		if it.Config {
			return it.Name == filepath.Base(s.Config)
		}
		return slices.Contains([]string{dbName, dbName + "-wal", dbName + "-shm"}, it.Name) || slices.Contains(s.Dirs, it.Name)
	}
	ok := strings.HasPrefix(j.Aside, asidePrefix) && !strings.Contains(j.Aside, "/")
	for _, it := range j.Items {
		ok = ok && known(it)
	}
	if !ok {
		return &Error{Key: "err.journal", Args: []any{filepath.Join(s.DataDir, journalName)}}
	}
	return s.undo(&j)
}

// Recover undoes a restore that a crash cut in half. The server calls it before
// opening the database; it does nothing in every other case.
func Recover(l Layout) error {
	l, err := l.normal()
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(l.DataDir, journalName)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	s, err := openSite(l, false)
	if err != nil {
		return err
	}
	s.Close()
	return nil
}
