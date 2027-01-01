package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) { o.mu.Lock(); defer o.mu.Unlock(); return o.b.Write(p) }
func (o *output) String() string              { o.mu.Lock(); defer o.mu.Unlock(); return o.b.String() }

func noEnv(string) string { return "" }

func freePort(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func TestStartOnEmptyDirectoryAndStop(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(context.Background())
	port, dir := freePort(t), t.TempDir()+"/new"
	var out output
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"--port", port, "--data", dir}, noEnv, &out, io.Discard) }()
	var link string
	for range 200 {
		if link = regexp.MustCompile(`http://localhost:\d+/setup\?code=\S+`).FindString(out.String()); link != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	r, err := http.Get(link)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Error(r.Status)
	}

	// The same port again: a clear message, and the data stay untouched.
	var errOut output
	if code := run(ctx, []string{"--port", port, "--data", dir}, noEnv, io.Discard, &errOut); code == 0 {
		t.Error("busy port was accepted")
	}
	for _, want := range []string{"Port " + port, "--port", "KACHANA_PORT", "kachana.conf"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("message lacks %q:\n%s", want, errOut.String())
		}
	}

	stop() // what SIGTERM does in main
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
}

func TestDemo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	start := func(command string) (int, string) {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		var out, errOut output
		done := make(chan int, 1)
		go func() {
			done <- run(ctx, []string{command, "--port", freePort(t), "--data", dir}, noEnv, &out, &errOut)
		}()
		for {
			select {
			case code := <-done:
				return code, out.String() + errOut.String()
			case <-time.After(20 * time.Millisecond):
				if strings.Contains(out.String(), "is running") {
					stop()
				}
			}
		}
	}
	for _, filled := range []bool{true, false} {
		code, out := start("demo")
		if code != 0 || !strings.Contains(out, "kachna123") || strings.Contains(out, "Filling") != filled {
			t.Fatalf("code %d\n%s", code, out)
		}
	}
}

func TestStartCleansUploads(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	key := "ab" + strings.Repeat("x", 30)
	lost := filepath.Join(dir, "uploads", "ab", key)
	if err := os.MkdirAll(filepath.Dir(lost), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lost, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(lost, old, old)
	ctx, stop := context.WithCancel(t.Context())
	var out output
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"--port", freePort(t), "--data", dir}, noEnv, &out, &out) }()
	for range 200 {
		if strings.Contains(out.String(), "is running") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	<-done
	if _, err := os.Stat(lost); !os.IsNotExist(err) || !strings.Contains(out.String(), "now removed: 1") {
		t.Errorf("%v\n%s", err, out.String())
	}
}

// Run scripts/licenses.sh when this fails.
func TestLicensesAreComplete(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if code := run(t.Context(), []string{"licenses"}, noEnv, &out, io.Discard); code != 0 {
		t.Fatalf("code %d", code)
	}
	info, ok := debug.ReadBuildInfo()
	if !ok || len(info.Deps) < 5 {
		t.Fatalf("dependencies are not known: %v", info)
	}
	for _, d := range info.Deps {
		if !strings.Contains(out.String(), "\n"+d.Path+" "+d.Version+"\n") {
			t.Errorf("no licence of %s %s", d.Path, d.Version)
		}
	}
	for _, want := range []string{"MIT License", "SIL OPEN FONT LICENSE", "The Go Authors"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing", want)
		}
	}
}
