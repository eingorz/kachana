package ops

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	manifestName   = "manifest.json"
	manifestFormat = 1
	manifestLimit  = 256 << 20
)

// Manifest is the last entry of a backup and lists everything before it.
type Manifest struct {
	Format  int       `json:"format"`
	App     string    `json:"app"`
	Version string    `json:"version"`
	Created time.Time `json:"created"`
	Schema  int       `json:"schema"`
	Files   []Entry   `json:"files"`
}

type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (m *Manifest) has(name string) bool {
	return slices.ContainsFunc(m.Files, func(e Entry) bool { return e.Path == name })
}

type archiveWriter struct {
	gz  *gzip.Writer
	tar *tar.Writer
	man Manifest
}

func newArchiveWriter(w io.Writer, man Manifest) *archiveWriter {
	// Most of the content is already compressed media.
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	return &archiveWriter{gz: gz, tar: tar.NewWriter(gz), man: man}
}

func (a *archiveWriter) add(ctx context.Context, name string, size int64, mod time.Time, r io.Reader) error {
	if err := a.tar.WriteHeader(&tar.Header{Name: name, Size: size, Mode: 0o600, ModTime: mod.Truncate(time.Second)}); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(a.tar, h), ctxReader{ctx, r}, size); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	a.man.Files = append(a.man.Files, Entry{name, size, hex.EncodeToString(h.Sum(nil))})
	return nil
}

func (a *archiveWriter) finish() error {
	b, err := json.MarshalIndent(a.man, "", " ")
	if err != nil {
		return err
	}
	if err := a.tar.WriteHeader(&tar.Header{Name: manifestName, Size: int64(len(b)), Mode: 0o600, ModTime: a.man.Created.Truncate(time.Second)}); err != nil {
		return err
	}
	if _, err := a.tar.Write(b); err != nil {
		return err
	}
	return errors.Join(a.tar.Close(), a.gz.Close())
}

// allowed says whether a backup may contain this path. Anything that could
// leave the data directory, or that Kachana does not know, is refused.
func (l Layout) allowed(name string) bool {
	if !fs.ValidPath(name) || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == '\\' || r == 0x7f }) {
		return false
	}
	if name == dbName || name == configName {
		return true
	}
	top, _, nested := strings.Cut(name, "/")
	return nested && slices.Contains(l.Dirs, top)
}

// readArchive checks a whole backup against its manifest. create receives the
// content of each file; the caller must not use any of it before readArchive
// succeeds.
func readArchive(ctx context.Context, l Layout, file io.Reader, create func(name string, mod time.Time) (io.WriteCloser, error)) (*Manifest, error) {
	bad := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Key: "err.archive", Err: err}
	}
	gz, err := gzip.NewReader(ctxReader{ctx, file})
	if err != nil {
		return nil, bad(err)
	}
	tr := tar.NewReader(gz)
	got := map[string]Entry{}
	var man *Manifest
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		// tar.ErrInsecurePath is covered by allowed.
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return nil, bad(err)
		}
		if h.Typeflag != tar.TypeReg {
			return nil, bad(fmt.Errorf("%q is not a regular file", h.Name))
		}
		if h.Name == manifestName {
			if man != nil {
				return nil, bad(errors.New("two manifests"))
			}
			man = &Manifest{}
			if err := json.NewDecoder(io.LimitReader(tr, manifestLimit)).Decode(man); err != nil {
				return nil, bad(err)
			}
			continue
		}
		if !l.allowed(h.Name) {
			return nil, bad(fmt.Errorf("unexpected path %q", h.Name))
		}
		if _, dup := got[h.Name]; dup {
			return nil, bad(fmt.Errorf("%q is there twice", h.Name))
		}
		w, err := create(h.Name, h.ModTime)
		if err != nil {
			return nil, err
		}
		sum := sha256.New()
		out := &errWriter{w: w}
		n, err := io.Copy(io.MultiWriter(sum, out), tr)
		if cerr := w.Close(); out.err == nil {
			out.err = cerr
		}
		if out.err != nil {
			return nil, out.err // a full disk is not a bad archive
		}
		if err != nil {
			return nil, bad(err)
		}
		got[h.Name] = Entry{h.Name, n, hex.EncodeToString(sum.Sum(nil))}
	}
	// The gzip checksum is only verified at its very end.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, bad(err)
	}
	switch {
	case man == nil:
		return nil, bad(errors.New("no manifest"))
	case man.App != "kachana" || man.Format < 1:
		return nil, bad(errors.New("not a Kachana backup"))
	case man.Format > manifestFormat:
		return nil, ErrTooNew
	case len(man.Files) != len(got):
		return nil, bad(errors.New("files do not match the manifest"))
	}
	for _, e := range man.Files {
		if got[e.Path] != e {
			return nil, bad(fmt.Errorf("checksum of %q does not match", e.Path))
		}
	}
	if _, ok := got[dbName]; !ok {
		return nil, bad(errors.New("no database"))
	}
	return man, nil
}

// Verify checks a backup without touching any data.
func Verify(ctx context.Context, l Layout, archive string) (*Manifest, error) {
	l, err := l.normal()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return verify(ctx, l, f)
}

func verify(ctx context.Context, l Layout, f io.Reader) (*Manifest, error) {
	return readArchive(ctx, l, f, func(string, time.Time) (io.WriteCloser, error) { return nopCloser{io.Discard}, nil })
}

// extract unpacks a verified backup into an empty private directory.
func (s *site) extract(ctx context.Context, archive string, to *os.Root) (*Manifest, error) {
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readArchive(ctx, s.Layout, f, func(name string, mod time.Time) (io.WriteCloser, error) {
		if dir := path.Dir(name); dir != "." {
			if err := s.mkdirAll(to, dir); err != nil {
				return nil, err
			}
		}
		out, err := to.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		if err := s.chown(to, name); err != nil {
			out.Close()
			return nil, err
		}
		return &timedFile{out, to, name, mod}, nil
	})
}

type timedFile struct {
	*os.File
	root *os.Root
	name string
	mod  time.Time
}

func (f *timedFile) Close() error {
	return errors.Join(f.File.Close(), f.root.Chtimes(f.name, f.mod, f.mod))
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil {
		e.err = err
	}
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
