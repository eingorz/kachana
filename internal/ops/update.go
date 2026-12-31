package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultReleaseURL is the directory of the newest release.
const DefaultReleaseURL = "https://github.com/eingorz/kachana/releases/latest/download"

const binaryLimit = 512 << 20

type UpdateOptions struct {
	Binary     string // file to replace
	Current    string // version of that file
	ReleaseURL string // empty means DefaultReleaseURL
	AllowHTTP  bool   // accept a release server without TLS
	Force      bool   // also install the same or an older version
	CheckOnly  bool   // only find out what is available
	Service    Service
	Health     Health
	// Step, when set, is told about progress. key is one of the "step." texts.
	Step func(key string, args ...any)
}

type UpdateResult struct {
	From, To string
	Updated  bool
	Backup   string
}

// Update installs a new release. Until the new version is downloaded and
// checked the server keeps running. Then it is stopped, backed up and started
// with the new binary; if it does not come up healthy, both the old binary and
// the old data return.
func Update(ctx context.Context, l Layout, o UpdateOptions) (*UpdateResult, error) {
	if o.Service == nil {
		return nil, errors.New("update needs a service")
	}
	if o.Step == nil {
		o.Step = func(string, ...any) {}
	}
	if o.ReleaseURL == "" {
		o.ReleaseURL = DefaultReleaseURL
	}
	s, err := openSite(l, false)
	if err != nil {
		return nil, err
	}
	defer s.Close()

	rel := &release{base: strings.TrimRight(o.ReleaseURL, "/"), http: o.AllowHTTP}
	if err := rel.load(ctx); err != nil {
		return nil, err
	}
	res := &UpdateResult{From: o.Current, To: rel.version}
	if !o.Force && !newer(rel.version, o.Current) || o.CheckOnly {
		return res, nil
	}

	o.Step("step.download", rel.version)
	next, err := rel.binary(ctx, filepath.Dir(o.Binary))
	if err != nil {
		return nil, err
	}
	defer os.Remove(next)
	if err := s.tryBinary(ctx, next, rel.version); err != nil {
		return nil, err
	}

	wasActive, err := o.Service.Active(ctx)
	if err != nil {
		return nil, err
	}
	always := context.WithoutCancel(ctx) // an interrupt still has to clean up
	restart := func(cause error) error {
		if !wasActive {
			return cause
		}
		err := o.Service.Start(always)
		if err == nil {
			err = o.Health.wait(always, "")
		}
		if err != nil {
			return &Error{Key: "err.oldstart", Err: errors.Join(cause, err)}
		}
		return cause
	}
	if wasActive {
		o.Step("step.stop")
		if err := o.Service.Stop(ctx); err != nil {
			return nil, restart(err)
		}
	}
	if err := s.checkStopped(ctx); err != nil {
		return nil, restart(err)
	}
	o.Step("step.backup")
	b, err := s.backup(ctx, BackupOptions{Version: o.Current}, "before-update-")
	if err != nil {
		return nil, restart(err)
	}
	res.Backup = b.Path

	previous := o.Binary + ".previous"
	if err := os.Remove(previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, restart(err)
	}
	if err := os.Link(o.Binary, previous); err != nil {
		return nil, restart(err)
	}
	if err := os.Rename(next, o.Binary); err != nil {
		os.Remove(previous)
		return nil, restart(err)
	}
	syncDir(filepath.Dir(o.Binary))

	o.Step("step.start", rel.version)
	err = o.Service.Start(ctx)
	if err == nil {
		err = o.Health.wait(ctx, rel.version)
	}
	if err == nil {
		if !wasActive {
			err = o.Service.Stop(ctx)
		}
		os.Remove(previous)
		res.Updated = true
		return res, err
	}

	cause := withLogs(always, o.Service, err)
	o.Step("step.rollback", o.Current)
	if err := s.rollback(always, o, previous, b.Path); err != nil {
		return nil, &Error{Key: "err.rollback", Args: []any{previous, b.Path}, Err: errors.Join(cause, err)}
	}
	return nil, restart(&Error{Key: "err.update", Args: []any{o.Current}, Err: cause})
}

func (s *site) rollback(ctx context.Context, o UpdateOptions, previous, backup string) error {
	if err := o.Service.Stop(ctx); err != nil {
		return err
	}
	if err := os.Rename(previous, o.Binary); err != nil {
		return err
	}
	syncDir(filepath.Dir(o.Binary))
	st, err := s.stage(ctx, RestoreOptions{Archive: backup})
	if err != nil {
		return err
	}
	defer st.Close()
	_, err = s.swap(st)
	return err
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// tryBinary runs "kachana version" to catch a wrong architecture or a broken
// file before the server is stopped.
func (s *site) tryBinary(ctx context.Context, file, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, "version")
	cmd.Dir = "/"
	setUser(cmd, s.uid, s.gid)
	out, err := cmd.CombinedOutput()
	if err == nil && !strings.Contains(string(out), strings.TrimPrefix(version, "v")) {
		err = fmt.Errorf("version says %q, expected %q", bytes.TrimSpace(out), version)
	}
	if err != nil {
		return &Error{Key: "err.binary", Err: err}
	}
	return nil
}

type release struct {
	base    string
	http    bool
	sums    map[string]string
	version string
}

var versionRE = regexp.MustCompile(`^v?[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)

func (r *release) load(ctx context.Context) error {
	b, err := r.small(ctx, "SHA256SUMS")
	if err != nil {
		return err
	}
	r.sums = map[string]string{}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) == 2 {
			r.sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	b, err = r.small(ctx, "VERSION")
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if err := r.check("VERSION", sum[:]); err != nil {
		return err
	}
	r.version = strings.TrimSpace(string(b))
	if !versionRE.MatchString(r.version) {
		return &Error{Key: "err.release", Args: []any{r.base}, Err: fmt.Errorf("bad version %q", r.version)}
	}
	return nil
}

func (r *release) check(name string, sum []byte) error {
	want, ok := r.sums[name]
	if !ok {
		return &Error{Key: "err.release", Args: []any{r.base}, Err: fmt.Errorf("%s is not in SHA256SUMS", name)}
	}
	if want != hex.EncodeToString(sum) {
		return &Error{Key: "err.checksum", Args: []any{name}}
	}
	return nil
}

func (r *release) get(ctx context.Context, name string) (io.ReadCloser, error) {
	fail := func(err error) (io.ReadCloser, error) {
		return nil, &Error{Key: "err.release", Args: []any{r.base}, Err: err}
	}
	u, err := url.Parse(r.base + "/" + name)
	if err != nil {
		return fail(err)
	}
	secure := func(u *url.URL) error {
		if u.Scheme == "https" || u.Scheme == "http" && r.http {
			return nil
		}
		return ErrInsecure
	}
	if err := secure(u); err != nil {
		return nil, err
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 30 * time.Second
	client := &http.Client{
		Transport: t,
		CheckRedirect: func(q *http.Request, via []*http.Request) error {
			if len(via) > 10 {
				return errors.New("too many redirects")
			}
			return secure(q.URL)
		},
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return fail(err)
	}
	req.Header.Set("User-Agent", "kachana-update")
	res, err := client.Do(req)
	if err != nil {
		return fail(err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return fail(fmt.Errorf("%s: %s", name, res.Status))
	}
	return res.Body, nil
}

func (r *release) small(ctx context.Context, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, err := r.get(ctx, name)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, 1<<20))
}

// binary downloads the server for this machine into dir and checks it.
func (r *release) binary(ctx context.Context, dir string) (file string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	name := "kachana-" + runtime.GOOS + "-" + runtime.GOARCH
	body, err := r.get(ctx, name)
	if err != nil {
		return "", err
	}
	defer body.Close()
	f, err := os.CreateTemp(dir, ".kachana.new-*")
	if err != nil {
		return "", err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(f.Name())
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, binaryLimit+1))
	if err != nil {
		return "", err
	}
	if n > binaryLimit {
		return "", &Error{Key: "err.release", Args: []any{r.base}, Err: fmt.Errorf("%s is too big", name)}
	}
	if err := r.check(name, h.Sum(nil)); err != nil {
		return "", err
	}
	return f.Name(), errors.Join(f.Chmod(0o755), f.Sync(), f.Close())
}

// newer compares versions like 1.2.3 and 1.3.0-rc1. A current version that is
// not a number, such as a development build, counts as old.
func newer(next, current string) bool {
	a, apre, aok := parseVersion(next)
	b, bpre, bok := parseVersion(current)
	if !aok || !bok {
		return strings.TrimPrefix(next, "v") != strings.TrimPrefix(current, "v")
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	if apre == "" || bpre == "" {
		return apre == "" && bpre != ""
	}
	return apre > bpre
}

func parseVersion(s string) (n [3]int, pre string, ok bool) {
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "v"), "+")
	s, pre, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return n, "", false
	}
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return n, "", false
		}
		n[i] = v
	}
	return n, pre, true
}
