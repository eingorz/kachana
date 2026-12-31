package push

import (
	"crypto/ecdh"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Subscription is what a browser hands over: where to send and how to encrypt.
type Subscription struct {
	Endpoint string
	P256dh   []byte // public key of the browser
	Auth     []byte // 16 byte secret
}

var (
	errSubscription = errors.New("invalid push subscription")
	errBlocked      = errors.New("push address is not public")
)

// ParseSubscription checks values that come from the user. The host is not
// resolved here: only the check at connection time (see newClient) counts.
func ParseSubscription(endpoint, p256dh, auth string) (Subscription, error) {
	var sub Subscription
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 1024 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Fragment != "" || u.Port() != "" && u.Port() != "443" {
		return sub, errSubscription
	}
	key, err1 := b64.DecodeString(strings.TrimRight(p256dh, "="))
	secret, err2 := b64.DecodeString(strings.TrimRight(auth, "="))
	if err1 != nil || err2 != nil || len(secret) != 16 {
		return sub, errSubscription
	}
	if _, err := ecdh.P256().NewPublicKey(key); err != nil {
		return sub, errSubscription
	}
	return Subscription{Endpoint: endpoint, P256dh: key, Auth: secret}, nil
}

// Ranges that IsGlobalUnicast and IsPrivate let through although nothing
// public lives there, or that wrap an IPv4 address.
var reserved = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return
}()

var publicV6 = netip.MustParsePrefix("2000::/3")

func publicAddr(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !publicV6.Contains(ip) {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// newClient returns a client for addresses chosen by users. The dialer checks
// the resolved IP right before connecting, so DNS tricks do not help. There is
// no proxy, because it would connect on our behalf, and no redirects.
func newClient(allowed func(netip.Addr) bool) *http.Client {
	d := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allowed(ap.Addr()) {
				return errBlocked
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            d.DialContext,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    10 * time.Second,
			MaxIdleConns:           20,
			IdleConnTimeout:        time.Minute,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
