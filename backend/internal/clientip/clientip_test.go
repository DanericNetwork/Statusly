package clientip

import (
	"net/http/httptest"
	"testing"
)

func TestFrom(t *testing.T) {
	tests := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"remote address", "192.0.2.1:1234", nil, "192.0.2.1"},
		{"one entry from Caddy", "10.0.0.2:1234", []string{"203.0.113.7"}, "203.0.113.7"},
		{"last entry wins", "10.0.0.2:1234", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{"last header wins", "10.0.0.2:1234", []string{"198.51.100.1", "203.0.113.7"}, "203.0.113.7"},
		{"mapped IPv4", "[::ffff:192.0.2.1]:1234", nil, "192.0.2.1"},
		{"IPv6 in header", "10.0.0.2:1234", []string{"2001:db8::1"}, "2001:db8::1"},
		{"zone dropped", "[fe80::1%eth0]:1234", nil, "fe80::1"},
		{"bad header falls back", "192.0.2.1:1234", []string{"junk"}, "192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			got, ok := From(r)
			if !ok || got.String() != tt.want {
				t.Errorf("From = %v, %v; want %s", got, ok, tt.want)
			}
		})
	}
}

func TestFromNoAddress(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = ""
	if got, ok := From(r); ok {
		t.Errorf("From = %v, true; want no address", got)
	}
}
