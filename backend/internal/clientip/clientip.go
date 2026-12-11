// Package clientip finds the visitor's address behind Caddy. Login
// throttling, sessions and other rate limits key on it.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// From returns the visitor's address. Caddy sends exactly one
// X-Forwarded-For entry, so the last entry is the one it wrote; a client
// can put anything before it. Without a usable header the connection's
// address is used. IPv4-mapped IPv6 addresses come back as IPv4.
func From(r *http.Request) (netip.Addr, bool) {
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		last := xff[len(xff)-1]
		if i := strings.LastIndexByte(last, ','); i >= 0 {
			last = last[i+1:]
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(last)); err == nil {
			return addr.Unmap().WithZone(""), true
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap().WithZone(""), true
}
