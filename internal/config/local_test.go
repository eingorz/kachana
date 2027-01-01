package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalAddress(t *testing.T) {
	a := netip.MustParseAddr
	home := []iface{{"docker0", a("172.17.0.1")}, {"br-1234", a("172.18.0.1")}, {"tailscale0", a("100.64.0.3")}, {"wg0", a("10.8.0.2")},
		{"enp1s0", a("192.168.1.20")}, {"lo", a("127.0.0.1")}, {"wlan0", a("192.168.1.30")}}
	for name, c := range map[string]struct {
		args      []string
		list      []iface
		outgoing  string
		lookup    string
		container bool
		want      string
	}{
		"behind a router":             {args: []string{"--url=http://198.51.100.7:6000"}, want: "http://192.168.1.20:6000"},
		"the way out is preferred":    {args: []string{"--url=http://198.51.100.7:6000"}, outgoing: "192.168.1.30", want: "http://192.168.1.30:6000"},
		"the way out is a VPN":        {args: []string{"--url=http://198.51.100.7:6000"}, outgoing: "10.8.0.2", want: "http://192.168.1.20:6000"},
		"another port outside":        {args: []string{"--url=http://198.51.100.7"}, want: "http://192.168.1.20:6000"},
		"port 80":                     {args: []string{"--url=http://198.51.100.7:81", "--port=80"}, want: "http://192.168.1.20"},
		"name of the router":          {args: []string{"--url=http://ducks.test:6000"}, lookup: "198.51.100.7", want: "http://192.168.1.20:6000"},
		"name of this machine":        {args: []string{"--url=http://ducks.test:6000"}, lookup: "203.0.113.9"},
		"name in the local network":   {args: []string{"--url=http://ducks.test:6000"}, lookup: "192.168.1.20"},
		"public address of its own":   {args: []string{"--url=http://203.0.113.9:6000"}},
		"already local":               {args: []string{"--url=http://192.168.1.20:6000"}},
		"only this computer":          {args: []string{"--url=http://198.51.100.7:6000", "--addr=127.0.0.1"}},
		"listens there":               {args: []string{"--url=http://198.51.100.7:6000", "--addr=192.168.1.20"}, want: "http://192.168.1.20:6000"},
		"listens elsewhere":           {args: []string{"--url=http://198.51.100.7:6000", "--addr=10.8.0.2"}},
		"no url":                      {},
		"https":                       {args: []string{"--url=https://ducks.test"}, lookup: "198.51.100.7"},
		"in a container":              {args: []string{"--url=http://198.51.100.7:6000"}, container: true},
		"only Docker and VPN":         {args: []string{"--url=http://198.51.100.7:6000"}, list: home[:4]},
		"turned off":                  {args: []string{"--url=http://198.51.100.7:6000", "--local-url=off"}},
		"set":                         {args: []string{"--url=http://198.51.100.7:6000", "--local-url=http://10.1.1.1:6000/"}, want: "http://10.1.1.1:6000"},
		"set, but HTTP next to HTTPS": {args: []string{"--url=https://ducks.test", "--local-url=http://10.1.1.1:6000"}},
		"both HTTPS":                  {args: []string{"--url=https://ducks.test", "--local-url=https://ducks.home.test"}, want: "https://ducks.home.test"},
	} {
		cfg, err := load(t, nil, append([]string{"--data", t.TempDir(), "--addr=0.0.0.0", "--port=6000"}, c.args...)...)
		if err != nil {
			t.Fatal(name, err)
		}
		if c.list == nil {
			c.list = home
		}
		old := system
		system = network{
			interfaces: func() []iface { return c.list },
			outgoing:   func() netip.Addr { ip, _ := netip.ParseAddr(c.outgoing); return ip },
			own:        func(ip netip.Addr) bool { return ip == a("203.0.113.9") },
			lookup:     func(string) []netip.Addr { return []netip.Addr{a(c.lookup)} },
			container:  func() bool { return c.container },
		}
		got := ""
		if u := cfg.Local(); u != nil {
			got = u.String()
		}
		if got != c.want || cfg.LocalLink("/x") != map[bool]string{true: c.want + "/x"}[c.want != ""] {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		system = old
	}
}

func TestLocalURLSetting(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte("url = http://198.51.100.7\nlocal-url = http://10.0.0.5:8080\n"), 0o600)
	if c, err := load(t, nil, "--data", dir); err != nil || c.LocalLink("/") != "http://10.0.0.5:8080/" {
		t.Error(c, err)
	}
	if c, err := load(t, map[string]string{"KACHANA_LOCAL_URL": "http://10.0.0.6"}, "--data", dir); err != nil || c.LocalLink("/") != "http://10.0.0.6/" {
		t.Error(c, err)
	}
	for _, bad := range []string{"10.0.0.5", "ftp://10.0.0.5", "http://10.0.0.5/x", "on"} {
		if _, err := load(t, nil, "--data", dir, "--local-url", bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

// What the system really says must not fail, whatever it is.
func TestInterfacesOfThisMachine(t *testing.T) {
	if !own(netip.MustParseAddr("127.0.0.1")) || own(netip.MustParseAddr("192.0.2.1")) {
		t.Error("own addresses")
	}
	for _, i := range interfaces() {
		if i.name == "" || !i.ip.Is4() || !own(i.ip) {
			t.Errorf("%+v", i)
		}
	}
}
