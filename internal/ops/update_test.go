package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// build compiles the stand-in for Kachana.
func build(t *testing.T, version, broken string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+version+" -X main.broken="+broken, "-o", out, "./testapp")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, err := os.ReadFile(out)
	check(t, err)
	return b
}

func publish(t *testing.T, version string, bin []byte) map[string][]byte {
	t.Helper()
	name := "kachana-" + runtime.GOOS + "-" + runtime.GOARCH
	files := map[string][]byte{"VERSION": []byte(version + "\n"), name: bin}
	sums := ""
	for n, b := range files {
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256(b), n)
	}
	files["SHA256SUMS"] = []byte(sums)
	return files
}

func serve(t *testing.T, files map[string][]byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

type updateRig struct {
	l   Layout
	o   UpdateOptions
	old []byte
}

func newRig(t *testing.T, old []byte) *updateRig {
	t.Helper()
	l := instance(t, 5)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	check(t, os.WriteFile(filepath.Join(l.DataDir, configName), fmt.Appendf(nil, "port = %d\n", port), 0o600))
	bin := filepath.Join(t.TempDir(), "kachana")
	check(t, os.WriteFile(bin, old, 0o755))
	p := &Process{Path: bin, Args: []string{"--data", l.DataDir}, UID: -1, GID: -1}
	t.Cleanup(func() { p.Stop(context.Background()) })
	return &updateRig{l, UpdateOptions{
		Binary: bin, Current: "1.0.0", AllowHTTP: true, Service: p,
		Health: Health{URL: HealthURL("", port), Timeout: 4 * time.Second, Settle: 300 * time.Millisecond},
	}, old}
}

func (r *updateRig) sameBinary(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(r.o.Binary)
	check(t, err)
	if !bytes.Equal(b, r.old) {
		t.Error("the binary changed")
	}
	names, _ := os.ReadDir(filepath.Dir(r.o.Binary))
	if len(names) != 1 {
		t.Errorf("left next to the binary: %v", names)
	}
}

// The tests that install and start programs must not run side by side. A program
// open for writing in one test is inherited by whatever another one is just
// starting, and the kernel refuses to run it ("text file busy") until that child
// gets to its exec. The real command does one update per process and starts
// nothing during the download, so only parallel tests can get there.
func TestUpdate(t *testing.T) {
	ctx := context.Background()
	v1, v2 := build(t, "1.0.0", ""), build(t, "1.1.0", "")

	t.Run("good", func(t *testing.T) {
		for _, running := range []bool{true, false} {
			r := newRig(t, v1)
			if running {
				check(t, r.o.Service.Start(ctx))
				check(t, r.o.Health.wait(ctx, "1.0.0"))
			}
			r.o.ReleaseURL = serve(t, publish(t, "1.1.0", v2))
			res, err := Update(ctx, r.l, r.o)
			check(t, err)
			if !res.Updated || res.To != "1.1.0" {
				t.Errorf("result %+v", res)
			}
			if on, _ := r.o.Service.Active(ctx); on != running {
				t.Errorf("running before: %v, after: %v", running, on)
			}
			if running {
				check(t, r.o.Health.wait(ctx, "1.1.0"))
			}
			if b, _ := os.ReadFile(r.o.Binary); !bytes.Equal(b, v2) {
				t.Error("the binary is not the new one")
			}
			if m, err := Verify(ctx, r.l, res.Backup); err != nil || m.Version != "1.0.0" {
				t.Errorf("backup: %v", err)
			}
			check(t, r.o.Service.Stop(ctx))
			if n := len(notes(t, r.l.DataDir)); n != 5 {
				t.Errorf("%d notes", n)
			}
		}
	})

	for _, kind := range []string{"crash", "sick"} {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, v1)
			want := notes(t, r.l.DataDir)
			check(t, r.o.Service.Start(ctx))
			check(t, r.o.Health.wait(ctx, "1.0.0"))
			r.o.ReleaseURL = serve(t, publish(t, "1.1.0", build(t, "1.1.0", kind)))
			_, err := Update(ctx, r.l, r.o)
			if !errors.Is(err, &Error{Key: "err.update"}) {
				t.Fatalf("got %v", err)
			}
			if kind == "crash" && !strings.Contains(err.Error(), "broken release") {
				t.Errorf("the log is missing in %v", err)
			}
			r.sameBinary(t)
			check(t, r.o.Health.wait(ctx, "1.0.0"))
			check(t, r.o.Service.Stop(ctx))
			if !slices.Equal(notes(t, r.l.DataDir), want) {
				t.Error("the data did not come back")
			}
			noLeftovers(t, r.l.DataDir)
		})
	}

	t.Run("interrupted", func(t *testing.T) {
		r := newRig(t, v1)
		check(t, r.o.Service.Start(ctx))
		check(t, r.o.Health.wait(ctx, "1.0.0"))
		r.o.ReleaseURL = serve(t, publish(t, "1.1.0", v2))
		c, cancel := context.WithCancel(ctx)
		r.o.Step = func(key string, _ ...any) {
			if key == "step.start" {
				cancel()
			}
		}
		if _, err := Update(c, r.l, r.o); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
		r.sameBinary(t)
		check(t, r.o.Health.wait(ctx, "1.0.0"))
	})

	t.Run("refused", func(t *testing.T) {
		badSum := publish(t, "1.1.0", v2)
		badSum["kachana-"+runtime.GOOS+"-"+runtime.GOARCH] = append(slices.Clone(v2), 'x')
		badVersion := publish(t, "1.1.0", v2)
		badVersion["VERSION"] = []byte("9.9.9\n")
		cases := map[string]struct {
			files map[string][]byte
			key   string
		}{
			"checksum":         {badSum, "err.checksum"},
			"version checksum": {badVersion, "err.checksum"},
			"lying version":    {publish(t, "1.2.0", v2), "err.binary"},
			"not runnable":     {publish(t, "1.1.0", []byte("\x7fELF junk")), "err.binary"},
			"empty server":     {nil, "err.release"},
		}
		for name, c := range cases {
			r := newRig(t, v1)
			before := tree(t, r.l.DataDir)
			r.o.ReleaseURL = serve(t, c.files)
			if _, err := Update(ctx, r.l, r.o); !errors.Is(err, &Error{Key: c.key}) {
				t.Errorf("%s: got %v", name, err)
			}
			r.sameBinary(t)
			if len(tree(t, r.l.DataDir)) != len(before) {
				t.Errorf("%s: the data changed", name)
			}
		}
		r := newRig(t, v1)
		r.o.ReleaseURL, r.o.AllowHTTP = serve(t, publish(t, "1.1.0", v2)), false
		if _, err := Update(ctx, r.l, r.o); !errors.Is(err, ErrInsecure) {
			t.Errorf("plain HTTP: got %v", err)
		}
		r.o.AllowHTTP, r.o.ReleaseURL = true, serve(t, publish(t, "1.0.0", v1))
		if res, err := Update(ctx, r.l, r.o); err != nil || res.Updated {
			t.Errorf("same version: %+v, %v", res, err)
		}
	})
}

// A server that does not start with the restored data gets its old data back.
// Not parallel for the same reason as TestUpdate.
func TestRestoreWithService(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, build(t, "1.0.0", ""))
	check(t, r.o.Service.Start(ctx))
	check(t, r.o.Health.wait(ctx, ""))
	b, err := Backup(ctx, r.l, BackupOptions{})
	check(t, err)
	o := RestoreOptions{Archive: b.Path, Service: r.o.Service, Health: r.o.Health}
	_, err = Restore(ctx, r.l, o)
	check(t, err)
	check(t, r.o.Health.wait(ctx, ""))

	bad := instance(t, 9)
	check(t, os.WriteFile(filepath.Join(bad.DataDir, configName), []byte("nonsense = 1\n"), 0o600))
	b, err = Backup(ctx, bad, BackupOptions{})
	check(t, err)
	o.Archive = b.Path
	if _, err := Restore(ctx, r.l, o); !errors.Is(err, &Error{Key: "err.restorestart"}) {
		t.Fatalf("got %v", err)
	}
	check(t, r.o.Health.wait(ctx, ""))
	check(t, r.o.Service.Stop(ctx))
	if n := len(notes(t, r.l.DataDir)); n != 5 {
		t.Errorf("%d notes", n)
	}
	noLeftovers(t, r.l.DataDir)
}

func TestNewer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		next, current string
		want          bool
	}{
		{"1.2.0", "1.1.9", true}, {"1.10.0", "1.9.0", true}, {"v1.0.0", "1.0.0", false}, {"1.0.0", "1.0.1", false},
		{"1.0.0", "1.0.0-rc1", true}, {"1.0.0-rc1", "1.0.0", false}, {"1.0.0-rc2", "1.0.0-rc1", true}, {"1.0.0", "dev", true},
	} {
		if got := newer(c.next, c.current); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.next, c.current, got)
		}
	}
}

func TestHealthHandler(t *testing.T) {
	t.Parallel()
	var sick error
	h := HealthHandler("1.0.0", func(context.Context) error { return sick })
	ask := func(path string) (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	for path, want := range map[string]int{"/healthz": 200, "/healthz?version=1.0.0": 200, "/healthz?version=2": 409} {
		if code, body := ask(path); code != want || strings.Contains(body, "1.0.0") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	sick = errors.New("no database")
	if code, body := ask("/healthz"); code != 503 || strings.Contains(body, "database") {
		t.Errorf("sick: %d %s", code, body)
	}
	for addr, want := range map[string]string{"::": "127.0.0.1:1", "0.0.0.0": "127.0.0.1:1", "::1": "[::1]:1", "10.0.0.1": "10.0.0.1:1"} {
		if got := HealthURL(addr, 1); got != "http://"+want+"/healthz" {
			t.Errorf("%s: %s", addr, got)
		}
	}
}

func TestCommands(t *testing.T) {
	t.Parallel()
	l := instance(t, 2)
	run := func(want int, command string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		a := App{Version: "1.0.0", Lang: "en", Out: &out, Err: &out, install: filepath.Join(t.TempDir(), "none")}
		a.Load = func(args []string) (Instance, []string, error) {
			// Stands in for a flag parser that knows only --data.
			if len(args) < 2 || args[0] != "--data" {
				return Instance{}, nil, fmt.Errorf("bad args %q", args)
			}
			return Instance{Layout: Layout{DataDir: args[1]}}, args[2:], nil
		}
		if code := a.Run(context.Background(), command, args); code != want {
			t.Errorf("%s %v: exit %d: %s", command, args, code, out.String())
		}
		return out.String()
	}
	file := filepath.Join(t.TempDir(), "b.tar.gz")
	run(0, "backup", "--output", file, "--data", l.DataDir)
	run(1, "backup", "--output="+file, "--data", l.DataDir)
	if out := run(0, "verify", "--data", l.DataDir, file); !strings.Contains(out, "1.0.0") {
		t.Error(out)
	}
	if out := run(0, "restore", "--keep-config", "--data", l.DataDir, file); !strings.Contains(out, asidePrefix) {
		t.Error(out)
	}
	run(2, "restore", "--data", l.DataDir)
	run(2, "backup", "--data", l.DataDir, "extra")
	run(2, "backup", "--output")
	run(0, "update", "--help")
	run(1, "backup", "--data", t.TempDir())
}

// Every text exists in both languages and takes the same arguments.
func TestTexts(t *testing.T) {
	t.Parallel()
	for key, s := range texts {
		if s[0] == "" || s[1] == "" || strings.Count(s[0], "%") != strings.Count(s[1], "%") {
			t.Errorf("%s: %q", key, s)
		}
	}
}
