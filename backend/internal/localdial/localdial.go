// Package localdial makes "localhost" in a URL stand for another host when
// this server dials it. In the dev stack the backend runs in a container,
// where localhost is the container itself; STATUSLY_TRANSFER_LOCALHOST
// (host.docker.internal there) lets it reach a second dev stack on the same
// machine, both to pull a transfer and to check the new server's identity.
package localdial

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"
)

// Env names the host that "localhost" stands for. Unset means localhost.
const Env = "STATUSLY_TRANSFER_LOCALHOST"

// IsLocalhost reports whether host names this machine.
func IsLocalhost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// DialFunc is the shape of net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Rewrite returns a dial function that dials alias, on the same port, in
// place of a localhost address, and dials every other address as is. An
// empty alias returns dial unchanged.
func Rewrite(alias string, dial DialFunc) DialFunc {
	if alias == "" {
		return dial
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && IsLocalhost(host) {
			addr = net.JoinHostPort(alias, port)
		}
		return dial(ctx, network, addr)
	}
}

// Transport returns a clone of http.DefaultTransport that dials alias in
// place of localhost, with connectTimeout to connect. An empty alias leaves
// the dialing as it is.
func Transport(alias string, connectTimeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if alias != "" {
		dialer := &net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}
		transport.DialContext = Rewrite(alias, dialer.DialContext)
	}
	return transport
}
