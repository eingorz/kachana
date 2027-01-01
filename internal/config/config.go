// Package config resolves how the server runs. Each value is taken from the
// first place that sets it: flag, environment variable, config file, default.
package config

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// FileName is the optional config file looked up inside the data directory.
const FileName = "kachana.conf"

const (
	DefaultAddr = "127.0.0.1"
	DefaultPort = 8080
	DefaultData = "kachana-data"
	// With TLS the server does HTTPS on its own, on TLSPort and HTTPPort.
	TLSPort  = 443
	HTTPPort = 80
)

type Config struct {
	Addr         string
	Port         int
	DataDir      string
	PublicURL    *url.URL
	URLIsDefault bool
	// LocalURL is the address for people in the same network as the server.
	// Without it the server may find out on its own, see Local.
	LocalURL       *url.URL
	NoLocalURL     bool
	TrustedProxies []netip.Prefix
	// TLS means that the server gets its own certificate for the host of
	// PublicURL, from ACMEURL or, when that is empty, from Let's Encrypt.
	TLS     bool
	ACMEURL string
	// File is the config file path, whether or not it exists.
	File string

	once   sync.Once
	behind bool // see elsewhere
}

// Error is a bad setting. It says where the value came from, so the message
// can point at the exact thing to fix.
type Error struct {
	Key, Value, Source, Reason string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s = %q (%s): %s", e.Key, e.Value, e.Source, e.Reason)
}

// Reasons are translation keys (see internal/i18n).
const (
	ReasonPort    = "cli.reason.port"
	ReasonAddr    = "cli.reason.addr"
	ReasonURL     = "cli.reason.url"
	ReasonProxy   = "cli.reason.proxy"
	ReasonUnknown = "cli.reason.unknown_key"
	ReasonSyntax  = "cli.reason.syntax"
	ReasonData    = "cli.reason.data"
	ReasonTLS     = "cli.reason.tls"
	ReasonTLSURL  = "cli.reason.tls_url"
	ReasonACME    = "cli.reason.acme"
)

// Keys are the options; texts for the help are in internal/i18n (cli.opt.*).
var Keys = []struct{ Name, Env string }{
	{"addr", "KACHANA_ADDR"},
	{"port", "KACHANA_PORT"},
	{"data", "KACHANA_DATA"},
	{"url", "KACHANA_URL"},
	{"local-url", "KACHANA_LOCAL_URL"},
	{"trusted-proxy", "KACHANA_TRUSTED_PROXY"},
	{"tls", "KACHANA_TLS"},
	{"acme-url", "KACHANA_ACME_URL"},
}

type value struct{ val, source string }

// Load parses args (without the program and command name). The remaining
// positional arguments are returned as well.
func Load(args []string, getenv func(string) string, errOut io.Writer) (*Config, []string, error) {
	fs := flag.NewFlagSet("kachana", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {}
	flags := map[string]*string{}
	for _, k := range Keys {
		flags[k.Name] = fs.String(k.Name, "", "")
	}
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}

	vals := map[string]value{}
	for _, k := range Keys {
		if v := getenv(k.Env); v != "" {
			vals[k.Name] = value{v, k.Env}
		}
	}
	fs.Visit(func(f *flag.Flag) { vals[f.Name] = value{*flags[f.Name], "--" + f.Name} })

	c := &Config{DataDir: DefaultData}
	dataFromFile := true
	if v, ok := vals["data"]; ok {
		if v.val == "" {
			return nil, nil, &Error{"data", v.val, v.source, ReasonData}
		}
		c.DataDir, dataFromFile = v.val, false
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return nil, nil, err
	}
	c.DataDir, c.File = abs, filepath.Join(abs, FileName)

	fromFile, err := readFile(c.File)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range fromFile {
		if _, set := vals[k]; !set {
			vals[k] = v
		}
	}
	// "data" in the file moves the database and uploads elsewhere. A relative
	// path is relative to the file, not to the current directory.
	if v, ok := fromFile["data"]; ok && dataFromFile {
		if v.val == "" {
			return nil, nil, &Error{"data", v.val, v.source, ReasonData}
		}
		c.DataDir = v.val
		if !filepath.IsAbs(c.DataDir) {
			c.DataDir = filepath.Join(filepath.Dir(c.File), c.DataDir)
		}
	}
	return c, fs.Args(), c.apply(vals)
}

func (c *Config) apply(vals map[string]value) error {
	c.Addr, c.Port = DefaultAddr, DefaultPort
	if v, ok := vals["addr"]; ok {
		host := strings.Trim(v.val, "[]")
		if _, err := netip.ParseAddr(host); err != nil && !validHost(host) {
			return &Error{"addr", v.val, v.source, ReasonAddr}
		}
		c.Addr = host
	}
	if v, ok := vals["tls"]; ok {
		if v.val != "auto" && v.val != "off" {
			return &Error{"tls", v.val, v.source, ReasonTLS}
		}
		if c.TLS = v.val == "auto"; c.TLS {
			c.Port = TLSPort
		}
	}
	if v, ok := vals["acme-url"]; ok {
		u, err := url.Parse(v.val)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			return &Error{"acme-url", v.val, v.source, ReasonACME}
		}
		c.ACMEURL = v.val
	}
	if v, ok := vals["port"]; ok {
		n, err := strconv.Atoi(v.val)
		if err != nil || n < 1 || n > 65535 {
			return &Error{"port", v.val, v.source, ReasonPort}
		}
		c.Port = n
	}
	if v, ok := vals["url"]; ok {
		u := site(v.val)
		if u == nil {
			return &Error{"url", v.val, v.source, ReasonURL}
		}
		c.PublicURL = u
	} else {
		c.URLIsDefault = true
		host := c.Addr
		if ip, err := netip.ParseAddr(host); err == nil && (ip.IsUnspecified() || ip.IsLoopback()) {
			host = "localhost"
		}
		c.PublicURL = &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(c.Port))}
	}
	if v, ok := vals["local-url"]; ok && v.val != "" {
		if c.NoLocalURL = v.val == "off"; !c.NoLocalURL {
			if c.LocalURL = site(v.val); c.LocalURL == nil {
				return &Error{"local-url", v.val, v.source, ReasonURL}
			}
		}
	}
	if c.TLS {
		// A certificate is only for a public name, and it is the only name the
		// server ever asks for.
		host := c.PublicURL.Hostname()
		_, err := netip.ParseAddr(host)
		if c.URLIsDefault || c.PublicURL.Scheme != "https" || err == nil || !strings.Contains(host, ".") {
			v := vals["tls"]
			return &Error{"tls", v.val, v.source, ReasonTLSURL}
		}
	}
	if v, ok := vals["trusted-proxy"]; ok {
		for _, s := range strings.Split(v.val, ",") {
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			p, err := netip.ParsePrefix(s)
			if err != nil {
				ip, err2 := netip.ParseAddr(s)
				if err2 != nil {
					return &Error{"trusted-proxy", s, v.source, ReasonProxy}
				}
				p = netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen())
			}
			c.TrustedProxies = append(c.TrustedProxies, p.Masked())
		}
	}
	return nil
}

// site parses the address of a whole site, or returns nil.
func site(s string) *url.URL {
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil
	}
	return u
}

func validHost(s string) bool {
	if s == "" {
		return false
	}
	letter := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		case r >= '0' && r <= '9', r == '-', r == '.':
		default:
			return false
		}
	}
	return letter
}

func readFile(path string) (map[string]value, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]value{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		src := fmt.Sprintf("%s:%d", path, n)
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, &Error{line, "", src, ReasonSyntax}
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"`)
		known := false
		for _, kk := range Keys {
			known = known || kk.Name == k
		}
		if !known {
			return nil, &Error{k, v, src, ReasonUnknown}
		}
		out[k] = value{v, src}
	}
	return out, sc.Err()
}

// Listen returns the host:port to bind.
func (c *Config) Listen() string { return net.JoinHostPort(c.Addr, strconv.Itoa(c.Port)) }

// HealthPort is where /healthz answers over plain HTTP.
func (c *Config) HealthPort() int {
	if c.TLS {
		return HTTPPort
	}
	return c.Port
}

// Secure reports whether cookies must only travel over HTTPS.
func (c *Config) Secure() bool { return c.PublicURL.Scheme == "https" }

// Link builds an absolute public link.
func (c *Config) Link(path string) string { return c.PublicURL.String() + path }
