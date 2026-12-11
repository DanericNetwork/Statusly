package tcpcheck

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// run validates cfg and checks it the way the check engine does.
func run(t *testing.T, cfg map[string]any) check.Result {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := New().Validate(raw); err != nil {
		t.Fatalf("Validate(%s): %v", raw, err)
	}
	return check.Run(t.Context(), New(), raw, 5*time.Second, discard)
}

// listen opens a listener on a free local port. The kernel completes the
// handshake whether or not anything accepts, so nothing has to.
func listen(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// closedPort is a local port nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestCheck(t *testing.T) {
	open := listen(t)
	closed := closedPort(t)
	tests := []struct {
		name    string
		host    string
		port    int
		status  check.Status
		message string
	}{
		{"listening", "127.0.0.1", open, check.Up, "connected to 127.0.0.1:" + strconv.Itoa(open)},
		{"host name", "localhost", open, check.Up, "connected to 127.0.0.1:" + strconv.Itoa(open)},
		{"connection refused", "127.0.0.1", closed, check.Down, "connection refused"},
		{"unknown host", "statusly-test.invalid", open, check.Down, "DNS: no such host statusly-test.invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			got := run(t, map[string]any{"host": tt.host, "port": tt.port})
			took := time.Since(start)
			if got.Status != tt.status || got.Message != tt.message {
				t.Errorf("got %s %q, want %s %q", got.Status, got.Message, tt.status, tt.message)
			}
			if got.Latency <= 0 || got.Latency > took {
				t.Errorf("latency %v, want more than 0 and at most the %v the check took", got.Latency, took)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		config string
		fields []string // the fields in error; none for valid
		whole  string   // a part of a whole-config error
	}{
		{"host name", `{"host": "db.example.com", "port": 5432}`, nil, ""},
		{"trailing dot", `{"host": "db.example.com.", "port": 5432}`, nil, ""},
		{"single label", `{"host": "postgres", "port": 5432}`, nil, ""},
		{"IPv4", `{"host": "192.0.2.10", "port": 22}`, nil, ""},
		{"IPv6", `{"host": "2001:db8::1", "port": 22}`, nil, ""},
		{"IPv6 in brackets", `{"host": "[2001:db8::1]", "port": 22}`, nil, ""},
		{"spaces around", `{"host": " db.example.com ", "port": 65535}`, nil, ""},
		{"empty", `{}`, []string{"host", "port"}, ""},
		{"no host", `{"host": "  ", "port": 22}`, []string{"host"}, ""},
		{"URL", `{"host": "https://example.com", "port": 443}`, []string{"host"}, ""},
		{"port in the host", `{"host": "db.example.com:5432", "port": 5432}`, []string{"host"}, ""},
		{"bad character", `{"host": "db example.com", "port": 5432}`, []string{"host"}, ""},
		{"empty label", `{"host": "db..example.com", "port": 5432}`, []string{"host"}, ""},
		{"label with a leading hyphen", `{"host": "-db.example.com", "port": 5432}`, []string{"host"}, ""},
		{"label too long", `{"host": "` + strings.Repeat("a", 64) + `.com", "port": 5432}`, []string{"host"}, ""},
		{"host too long", `{"host": "` + strings.Repeat("a.", 127) + `com", "port": 5432}`, []string{"host"}, ""},
		{"port 0", `{"host": "db.example.com", "port": 0}`, []string{"port"}, ""},
		{"port too high", `{"host": "db.example.com", "port": 65536}`, []string{"port"}, ""},
		{"port as text", `{"host": "db.example.com", "port": "5432"}`, []string{"port"}, ""},
		{"port with a fraction", `{"host": "db.example.com", "port": 22.5}`, []string{"port"}, ""},
		{"unknown setting", `{"host": "db.example.com", "port": 22, "timeout": 5}`, nil, `unknown setting "timeout"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := New().Validate(json.RawMessage(tt.config))
			fe, isFields := errors.AsType[check.FieldErrors](err)
			switch {
			case tt.whole != "":
				if err == nil || isFields || !strings.Contains(err.Error(), tt.whole) {
					t.Errorf("Validate = %v, want an error about %q", err, tt.whole)
				}
			case len(tt.fields) == 0:
				if err != nil {
					t.Errorf("Validate: %v", err)
				}
			default:
				if len(fe) != len(tt.fields) {
					t.Fatalf("Validate = %v, want only %v", err, tt.fields)
				}
				for _, f := range tt.fields {
					if _, ok := fe[f]; !ok {
						t.Errorf("Validate = %v, want an error for %s", err, f)
					}
				}
			}
		})
	}
}
