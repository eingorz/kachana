package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func load(t *testing.T, env map[string]string, args ...string) (*Config, error) {
	t.Helper()
	c, _, err := Load(args, func(k string) string { return env[k] }, io.Discard)
	return c, err
}

func TestPrecedence(t *testing.T) {
	dir := t.TempDir()
	c, err := load(t, nil, "--data", dir)
	if err != nil || c.Listen() != "127.0.0.1:8080" || c.PublicURL.String() != "http://localhost:8080" || c.Secure() {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	os.WriteFile(filepath.Join(dir, FileName), []byte("# comment\nport = 1111\naddr = 0.0.0.0\nurl = \"https://ducks.test/\"\n"), 0o600)
	c, err = load(t, map[string]string{"KACHANA_DATA": dir})
	if err != nil || c.Listen() != "0.0.0.0:1111" || c.Link("/x") != "https://ducks.test/x" || !c.Secure() {
		t.Fatalf("file: %+v %v", c, err)
	}
	env := map[string]string{"KACHANA_DATA": dir, "KACHANA_PORT": "2222"}
	if c, err = load(t, env); err != nil || c.Port != 2222 {
		t.Fatalf("env over file: %+v %v", c, err)
	}
	if c, err = load(t, env, "--port", "3333"); err != nil || c.Port != 3333 || c.Addr != "0.0.0.0" {
		t.Fatalf("flag over env: %+v %v", c, err)
	}
}

func TestDataFromFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte("data = elsewhere\n"), 0o600)
	t.Chdir(filepath.Dir(dir))
	c, err := load(t, map[string]string{"KACHANA_DATA": ""}, "--data", dir)
	if err != nil || c.DataDir != dir {
		t.Errorf("a flag must win over the file: %s %v", c.DataDir, err)
	}
	os.Mkdir(DefaultData, 0o700)
	defer os.RemoveAll(DefaultData)
	os.WriteFile(filepath.Join(DefaultData, FileName), []byte("data = elsewhere\n"), 0o600)
	want, _ := filepath.Abs(filepath.Join(DefaultData, "elsewhere"))
	if c, err = load(t, nil); err != nil || c.DataDir != want {
		t.Errorf("data from the file: %s %v", c.DataDir, err)
	}
}

func TestBadValues(t *testing.T) {
	dir := t.TempDir()
	for _, c := range [][2]string{{"port", "0"}, {"port", "70000"}, {"port", "abc"}, {"port", ""}, {"addr", "a b"}, {"addr", "300.1.1.1"},
		{"url", "ducks.test"}, {"url", "ftp://x"}, {"url", "https://x/path"}, {"trusted-proxy", "nginx"}} {
		_, err := load(t, nil, "--data", dir, "--"+c[0], c[1])
		var bad *Error
		if !errors.As(err, &bad) || bad.Key != c[0] || bad.Source != "--"+c[0] {
			t.Errorf("%v: %v", c, err)
		}
	}
	for _, line := range []string{"prot = 1", "nonsense", "port = x"} {
		os.WriteFile(filepath.Join(dir, FileName), []byte(line), 0o600)
		var bad *Error
		if _, err := load(t, nil, "--data", dir); !errors.As(err, &bad) || bad.Source != filepath.Join(dir, FileName)+":1" {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestTLS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c, err := load(t, nil, "--data", dir, "--tls", "auto", "--url", "https://ducks.example.com")
	if err != nil || !c.TLS || c.Port != 443 || c.HealthPort() != 80 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = load(t, nil, "--data", dir, "--tls", "off"); err != nil || c.TLS || c.Port != 8080 || c.HealthPort() != 8080 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, args := range [][]string{
		{"--tls", "yes"}, {"--tls", "auto"}, {"--tls", "auto", "--url", "http://ducks.example.com"},
		{"--tls", "auto", "--url", "https://192.0.2.1"}, {"--tls", "auto", "--url", "https://localhost"},
		{"--acme-url", "http://ca.example.com"},
	} {
		var bad *Error
		if _, err := load(t, nil, append([]string{"--data", dir}, args...)...); !errors.As(err, &bad) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// 0.3.0 had one more option. Servers that were set up with it have to start.
func TestRetiredOption(t *testing.T) {
	dir := t.TempDir()
	for _, line := range []string{"local-url = http://192.168.1.20:9000", "local-url = off", "local-url=", "local-url = nonsense"} {
		os.WriteFile(filepath.Join(dir, FileName), []byte("url = http://ducks.test\n"+line+"\nport = 9000\n"), 0o600)
		c, rest, err := Load([]string{"--data", dir, "--local-url", "off", "file"}, func(k string) string {
			return map[string]string{"KACHANA_LOCAL_URL": "x"}[k]
		}, io.Discard)
		if err != nil || c.Port != 9000 || c.Link("/x") != "http://ducks.test/x" || len(rest) != 1 {
			t.Errorf("%s: %+v %v %v", line, c, rest, err)
		}
	}
}
