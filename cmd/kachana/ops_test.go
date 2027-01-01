package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/config"
	"github.com/eingorz/kachana/internal/demo"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/ops"
	"github.com/eingorz/kachana/internal/store"
)

func env(kv ...string) func(string) string {
	return func(k string) string {
		for i := 0; i < len(kv); i += 2 {
			if kv[i] == k {
				return kv[i+1]
			}
		}
		return ""
	}
}

func command(t *testing.T, getenv func(string) string, args ...string) (int, string) {
	t.Helper()
	var out output
	code := run(context.Background(), args, getenv, &out, &out)
	return code, out.String()
}

func TestConfigCommand(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	conf := filepath.Join(dir, config.FileName)
	before := "# mine\nport = 8080\naddr = 127.0.0.1\nurl = http://192.168.1.5:8080\nport = 8081\n"
	write := func(s string) {
		if err := os.WriteFile(conf, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		b, err := os.ReadFile(conf)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write(strings.Replace(before, "8081", "8080", 1))
	port := freePort(t)
	code, out := command(t, noEnv, "config", "--data", dir, "--port", port)
	if code != 0 || !strings.Contains(out, "restart") || !strings.Contains(out, "log in again") {
		t.Fatalf("%d %s", code, out)
	}
	if want := "# mine\nport = " + port + "\naddr = 127.0.0.1\nurl = http://192.168.1.5:" + port + "\n"; read() != want {
		t.Errorf("config:\n%s\nwant:\n%s", read(), want)
	}
	if fi, err := os.Stat(conf); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
	if code, out = command(t, noEnv, "config", "--data", dir); code != 0 || !strings.Contains(out, port) {
		t.Errorf("%d %s", code, out)
	}

	// Refused changes leave the file alone.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, busy, _ := net.SplitHostPort(ln.Addr().String())
	was := read()
	for _, c := range []struct{ option, value, want string }{
		{"--port", busy, "already"}, {"--port", "99999", "65535"}, {"--port", "", "65535"},
		{"--url", "ducks.example.com", "https://"}, {"--url", "https://x.test/path", "https://"},
	} {
		if code, out := command(t, noEnv, "config", "--data", dir, c.option, c.value); code == 0 || !strings.Contains(out, c.want) {
			t.Errorf("%s %q: %d %s", c.option, c.value, code, out)
		}
	}
	if read() != was {
		t.Error("a refused change was written")
	}

	// A public address without a port stays, only the proxy needs to know.
	command(t, noEnv, "config", "--data", dir, "--url", "https://ducks.test/")
	code, out = command(t, env("KACHANA_PORT", "1"), "config", "--data", dir, "--port", freePort(t))
	if code != 0 || !strings.Contains(out, "reverse proxy") || !strings.Contains(out, "KACHANA_PORT") || !strings.Contains(read(), "url = https://ducks.test\n") {
		t.Errorf("%d %s\n%s", code, out, read())
	}
	// An option that is gone disappears with the next use, whatever it is.
	const clean = "# mine\nurl = https://ducks.test\n"
	for _, args := range [][]string{{}, {"--url", "https://ducks.test"}, {"--local-url", "off"}} {
		write("# mine\nlocal-url = http://192.168.1.5:8080\nurl = https://ducks.test\n local-url=off\n")
		if code, out := command(t, noEnv, append([]string{"config", "--data", dir}, args...)...); code != 0 || read() != clean || strings.Contains(out, "192.168") {
			t.Errorf("%v: %d %s\n%s", args, code, out, read())
		}
	}
	write("tls = auto\nurl = https://ducks.test\n")
	if code, _ := command(t, noEnv, "config", "--data", dir, "--url", "http://ducks.test"); code == 0 {
		t.Error("tls = auto accepted a public URL without HTTPS")
	}
	if code, out := command(t, noEnv, "config", "--data", dir, "--url", "https://geese.test"); code != 0 || !strings.Contains(read(), "tls = auto\nurl = https://geese.test\n") {
		t.Errorf("%s\n%s", out, read())
	}
}

func TestBackupAndRestoreOfARealInstance(t *testing.T) {
	t.Parallel()
	ctx, dir := context.Background(), t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := demo.Fill(ctx, st, "cs"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	port := freePort(t)
	serve, stop := context.WithCancel(ctx)
	defer stop()
	var out output
	done := make(chan int, 1)
	go func() { done <- run(serve, []string{"--data", dir, "--port", port}, noEnv, &out, &out) }()
	health := "http://127.0.0.1:" + port + ops.HealthPath
	get := func(u string) int {
		r, err := http.Get(u)
		if err != nil {
			return 0
		}
		defer r.Body.Close()
		io.Copy(io.Discard, r.Body)
		return r.StatusCode
	}
	for range 200 {
		if get(health) == 200 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if a, b := get(health+"?version="+version), get(health+"?version=other"); a != 200 || b != 409 {
		t.Errorf("health of this version %d, of another %d\n%s", a, b, out.String())
	}

	certs := filepath.Join(dir, certsDir)
	os.MkdirAll(certs, 0o700)
	os.WriteFile(filepath.Join(certs, "ducks.test"), []byte("certificate"), 0o600)
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	if code, out := command(t, noEnv, "backup", "--data", dir, "--output", archive); code != 0 || strings.Contains(out, "Not in the backup") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := command(t, noEnv, "restore", "--data", dir, archive); code == 0 || !strings.Contains(out, "Stop it") {
		t.Errorf("restore under a running server: %d %s", code, out)
	}
	stop()
	<-done
	if code, out := command(t, noEnv, "verify", "--data", dir, archive); code != 0 {
		t.Errorf("%s", out)
	}
	other := t.TempDir()
	if code, out := command(t, noEnv, "restore", "--data", other, archive); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if b, err := os.ReadFile(filepath.Join(other, certsDir, "ducks.test")); err != nil || string(b) != "certificate" {
		t.Errorf("certificate: %q %v", b, err)
	}
	a, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := store.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	// The key given here is stored only when there is none yet.
	fresh := []byte("fresh")
	ka, err := a.Push().VAPIDKey(ctx, fresh)
	if err != nil || bytes.Equal(ka, fresh) {
		t.Fatalf("the server has no push key: %v", err)
	}
	if kb, err := b.Push().VAPIDKey(ctx, fresh); err != nil || !bytes.Equal(ka, kb) {
		t.Errorf("push key differs: %v", err)
	}
	reactions, err := b.Reactions(ctx)
	if err != nil || len(reactions) == 0 {
		t.Fatalf("%d reactions, %v", len(reactions), err)
	}
	for _, r := range reactions {
		if f, _, err := b.OpenFile(ctx, r.Key, false); err != nil {
			t.Errorf("image of :%s:: %v", r.Name, err)
		} else {
			f.Close()
		}
	}
}

func TestPlainPortWithTLS(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{TLS: true, DataDir: t.TempDir(), PublicURL: &url.URL{Scheme: "https", Host: "ducks.test"}}
	certs := newCertificates(cfg, log.New(io.Discard, "", 0), func(s string, _ ...any) string { return s })
	h := certs.HTTPHandler(plainHandler(cfg, ops.HealthHandler("1", nil)))
	ask := func(method, target, host string) *http.Response {
		r := httptest.NewRequest(method, target, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result()
	}
	for _, host := range []string{"ducks.test", "evil.test"} {
		if r := ask("GET", "/t/1?a=b", host); r.StatusCode != 302 || r.Header.Get("Location") != "https://ducks.test/t/1?a=b" {
			t.Errorf("%s: %d %s", host, r.StatusCode, r.Header.Get("Location"))
		}
	}
	if r := ask("GET", "/healthz", "127.0.0.1"); r.StatusCode != 200 {
		t.Errorf("health %d", r.StatusCode)
	}
	if r := ask("POST", "/login", "ducks.test"); r.StatusCode != 400 {
		t.Errorf("a password over HTTP: %d", r.StatusCode)
	}
	if certs.HostPolicy(context.Background(), "ducks.test") != nil || certs.HostPolicy(context.Background(), "evil.test") == nil {
		t.Error("certificates are not limited to the public URL")
	}
}

func TestCSSCommandAndBrandInBackup(t *testing.T) {
	t.Parallel()
	ctx, dir := context.Background(), t.TempDir()
	if code, out := command(t, noEnv, "css", "off", "--data", filepath.Join(dir, "none")); code == 0 || !strings.Contains(out, "no instance") {
		t.Errorf("%d %s", code, out)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() // open like in a running server
	if code, out := command(t, noEnv, "css", "--data", dir); code != 0 || !strings.Contains(out, "no custom CSS") {
		t.Errorf("%d %s", code, out)
	}
	for kind, name := range map[string]string{store.BrandLogo: "logo", store.BrandMascot: "mascot", store.BrandIcon: "icon-192", store.BrandCSS: "css"} {
		if err := st.SetBrand(ctx, kind, map[string]media.File{name: {Data: []byte("data " + name), Mime: "x/" + name}}, store.Paint{Outline: kind == store.BrandMascot, Invert: map[string]string{store.BrandLogo: "light"}[kind], Chosen: kind == store.BrandLogo}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		off  bool
	}{{[]string{"css", "off", "--data", dir}, true}, {[]string{"css", "--data", dir}, true}, {[]string{"css", "--data", dir, "on"}, false}, {[]string{"css", "off", "--data=" + dir}, true}} {
		code, out := command(t, noEnv, c.args...)
		now, err := st.Settings(ctx)
		if code != 0 || err != nil || now.CSSOff != c.off || strings.Contains(out, "is off") != c.off {
			t.Errorf("%v: %d %s %v", c.args, code, out, err)
		}
	}
	if code, _ := command(t, noEnv, "css", "pryč", "--data", dir); code == 0 {
		t.Error("an unknown word was accepted")
	}

	if err := st.SetLogoText(ctx, "Řízek <b>", true); err != nil {
		t.Fatal(err)
	}
	archive, other := filepath.Join(t.TempDir(), "a.tar.gz"), t.TempDir()
	if code, out := command(t, noEnv, "backup", "--data", dir, "--output", archive); code != 0 {
		t.Fatal(out)
	}
	if code, out := command(t, noEnv, "restore", "--data", other, archive); code != 0 {
		t.Fatal(out)
	}
	b, err := store.Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	was, _ := st.Settings(ctx)
	if now, err := b.Settings(ctx); err != nil || now != was || now.LogoText != "Řízek <b>" || !now.LogoOn || !now.Brand.Mascot.Outline || now.Brand.Logo.Invert != "light" || !now.Brand.Logo.Chosen || !now.Brand.Icon.Set() {
		t.Errorf("%+v\n%+v %v", was, now, err)
	}
	if data, mime, _, err := b.BrandFile(ctx, "logo"); err != nil || string(data) != "data logo" || mime != "x/logo" {
		t.Errorf("%q %q %v", data, mime, err)
	}
}

func TestHealthCommand(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(ops.HealthHandler(version, nil))
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	if code, out := command(t, noEnv, "health", "--data", t.TempDir(), "--port", port); code != 0 {
		t.Errorf("%d %s", code, out)
	}
	srv.Close()
	if code, _ := command(t, noEnv, "health", "--data", t.TempDir(), "--port", port); code == 0 {
		t.Error("a stopped server is healthy")
	}
}
