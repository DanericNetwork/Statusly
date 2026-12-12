package localdial

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestIsLocalhost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "status.localhost": true,
		"127.0.0.1": true, "::1": true,
		"example.com": false, "localhost.example.com": false, "10.0.0.1": false,
	} {
		if got := IsLocalhost(host); got != want {
			t.Errorf("IsLocalhost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestRewrite(t *testing.T) {
	var dialed string
	errDialed := errors.New("dialed")
	record := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return nil, errDialed
	}
	for _, tc := range []struct{ alias, addr, want string }{
		{"host.docker.internal", "localhost:8082", "host.docker.internal:8082"},
		{"host.docker.internal", "127.0.0.1:8082", "host.docker.internal:8082"},
		{"host.docker.internal", "[::1]:8082", "host.docker.internal:8082"},
		{"host.docker.internal", "example.com:443", "example.com:443"},
		{"", "localhost:8082", "localhost:8082"},
	} {
		dialed = ""
		if _, err := Rewrite(tc.alias, record)(context.Background(), "tcp", tc.addr); !errors.Is(err, errDialed) {
			t.Fatalf("dial %s: %v", tc.addr, err)
		}
		if dialed != tc.want {
			t.Errorf("alias %q: dial %s dialed %s, want %s", tc.alias, tc.addr, dialed, tc.want)
		}
	}
}
