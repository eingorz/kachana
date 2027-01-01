package config

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// People in the same network as the server often cannot open its public
// address, because the router does not return the connection inside. They need
// the local one. It is only ever a setting or an address of this machine;
// nothing that comes with a request can get into a link.

// iface is a network interface with one address.
type iface struct {
	name string
	ip   netip.Addr
}

// network is what the guess asks the system. Tests replace it.
type network struct {
	interfaces func() []iface
	outgoing   func() netip.Addr // the address used for the internet
	own        func(netip.Addr) bool
	lookup     func(host string) []netip.Addr
	container  func() bool
}

var system = network{interfaces, outgoing, own, lookup, container}

// Local returns the address for people in the same network as the server, or
// nil when there is none, or when it would not work.
func (c *Config) Local() *url.URL {
	u := c.LocalURL
	if u == nil && !c.NoLocalURL {
		u = c.guess(system)
	}
	// With HTTPS the login needs a secure cookie, which HTTP cannot carry.
	if u == nil || c.Secure() && u.Scheme != "https" || u.String() == c.PublicURL.String() {
		return nil
	}
	return u
}

// LocalLink is Link for people in the same network, or "".
func (c *Config) LocalLink(path string) string {
	if u := c.Local(); u != nil {
		return u.String() + path
	}
	return ""
}

func (c *Config) guess(sys network) *url.URL {
	// The address inside a container is of no use outside of it.
	if c.URLIsDefault || c.Secure() || c.TLS || sys.container() {
		return nil
	}
	listens, err := netip.ParseAddr(c.Addr)
	if err != nil || listens.IsLoopback() {
		return nil
	}
	ip := pickLocal(sys.interfaces(), sys.outgoing())
	if !listens.IsUnspecified() && listens.Unmap() != ip {
		return nil
	}
	if !ip.IsValid() || !c.elsewhere(sys) {
		return nil
	}
	host := ip.String()
	if c.Port != 80 {
		host = net.JoinHostPort(host, strconv.Itoa(c.Port))
	}
	return &url.URL{Scheme: "http", Host: host}
}

// elsewhere reports whether the public address belongs to something in front
// of this machine, such as a router. A private address is for the local network
// already. What a name means is asked once.
func (c *Config) elsewhere(sys network) bool {
	c.once.Do(func() {
		host := c.PublicURL.Hostname()
		ips := []netip.Addr{}
		if ip, err := netip.ParseAddr(host); err == nil {
			ips = append(ips, ip)
		} else if host == "localhost" {
			return
		} else {
			ips = sys.lookup(host)
		}
		c.behind = !slices.ContainsFunc(ips, func(ip netip.Addr) bool {
			ip = ip.Unmap()
			return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || sys.own(ip)
		})
	})
	return c.behind
}

// notLocal are the beginnings of names of interfaces that lead to containers,
// virtual machines and VPNs.
var notLocal = []string{"lo", "docker", "br-", "veth", "virbr", "vnet", "vmnet", "vboxnet", "lxcbr", "lxdbr", "incusbr", "cni", "flannel", "cali", "podman", "kube",
	"tun", "tap", "wg", "tailscale", "zt", "ppp", "ipsec", "nordlynx", "proton", "mullvad", "ham", "utun", "he-"}

// pickLocal prefers the interface that leads to the internet.
func pickLocal(list []iface, outgoing netip.Addr) netip.Addr {
	var first netip.Addr
	for _, i := range list {
		ip := i.ip.Unmap()
		if !ip.Is4() || !ip.IsPrivate() || slices.ContainsFunc(notLocal, func(p string) bool { return strings.HasPrefix(i.name, p) }) {
			continue
		}
		if ip == outgoing.Unmap() {
			return ip
		}
		if !first.IsValid() {
			first = ip
		}
	}
	return first
}

// outgoing sends nothing: connecting a UDP socket only picks the route.
func outgoing() netip.Addr {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return netip.Addr{}
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
}

// own tries to use the address, which needs no list of interfaces.
func own(ip netip.Addr) bool {
	conn, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func lookup(host string) []netip.Addr {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	return ips
}

func container() bool {
	if os.Getenv("KACHANA_IMAGE") != "" { // see Dockerfile
		return true
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}
