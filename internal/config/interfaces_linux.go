package config

import (
	"net/netip"
	"os"

	"golang.org/x/sys/unix"
)

// interfaces does not use the package net: that needs a netlink socket, which
// the service from install.sh may not open.
func interfaces() []iface {
	names, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	var out []iface
	for _, n := range names {
		r, err := unix.NewIfreq(n.Name())
		if err != nil || unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, r) != nil || r.Uint16()&unix.IFF_UP == 0 || r.Uint16()&unix.IFF_POINTOPOINT != 0 {
			continue
		}
		if r, err = unix.NewIfreq(n.Name()); err != nil || unix.IoctlIfreq(fd, unix.SIOCGIFADDR, r) != nil {
			continue
		}
		if b, err := r.Inet4Addr(); err == nil {
			if ip, ok := netip.AddrFromSlice(b); ok {
				out = append(out, iface{n.Name(), ip})
			}
		}
	}
	return out
}
