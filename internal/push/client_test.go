package push

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPublicAddr(t *testing.T) {
	for _, s := range []string{"1.1.1.1", "142.250.1.1", "17.57.144.1", "2606:4700::1111", "2a00:1450::1", "::ffff:1.1.1.1"} {
		if !publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
	for _, s := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.1", "127.8.8.8", "169.254.169.254", "172.16.0.1", "172.31.255.255",
		"192.0.0.1", "192.0.2.1", "192.168.1.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1", "64:ff9b::7f00:1", "64:ff9b:1::1", "100::1",
		"2001::1", "2001:db8::1", "2002:7f00:1::", "3fff::1", "fc00::1", "fd12::1", "fe80::1", "fe80::1%eth0", "fec0::1", "ff02::1",
	} {
		if publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s allowed", s)
		}
	}
}

// The address is checked after resolving, whatever the name looks like.
func TestClientRefusesLocalAddresses(t *testing.T) {
	hit := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	// A proxy would connect for us, past the check.
	t.Setenv("HTTPS_PROXY", srv.URL)
	c := newClient(publicAddr)
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	for _, host := range []string{"127.0.0.1", "localhost", "[::1]", "[::ffff:127.0.0.1]", "2130706433", "0x7f.1"} {
		_, err := c.Get("https://" + host + port)
		if err == nil {
			t.Errorf("%s: connected", host)
		} else if (host[0] == '1' || host[0] == '[' || host == "localhost") && !errors.Is(err, errBlocked) {
			t.Errorf("%s: %v", host, err)
		}
	}
	if hit {
		t.Error("request got through")
	}
}

func TestParseSubscription(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	key, auth := b64.EncodeToString(ua.PublicKey().Bytes()), b64.EncodeToString(make([]byte, 16))
	for _, ok := range []string{"https://push.example/abc", "https://push.example:443/a?b=c"} {
		if _, err := ParseSubscription(ok, key+"=", auth+"=="); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "abc", "/x", "http://push.example/", "ftp://push.example/", "https:///x", "https://u:p@push.example/", "https://push.example:8443/",
		"https://push.example/#x", "https://push.example/\n", "file:///etc/passwd", "https://push.example/" + strings.Repeat("a", 1024),
	} {
		if _, err := ParseSubscription(bad, key, auth); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	offCurve := ua.PublicKey().Bytes()
	offCurve[64] ^= 1
	for _, k := range []string{"", "!", key[:20], b64.EncodeToString(offCurve)} {
		if _, err := ParseSubscription("https://push.example/", k, auth); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
	for _, a := range []string{"", "!", "AAAA"} {
		if _, err := ParseSubscription("https://push.example/", key, a); err == nil {
			t.Errorf("auth %q accepted", a)
		}
	}
}
