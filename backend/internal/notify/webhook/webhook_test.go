package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

type received struct {
	header http.Header
	body   []byte
}

// receiver records requests and answers with code.
func receiver(t *testing.T, code int) (srv *httptest.Server, got chan received) {
	t.Helper()
	got = make(chan received, 1)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.Header.Clone(), body}
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func config(t *testing.T, c Config) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSendBody(t *testing.T) {
	at := time.Date(2026, 1, 2, 4, 4, 5, 0, time.FixedZone("CET", 3600))
	api := &notify.Monitor{ID: 7, Name: "API"}
	tests := []struct {
		name string
		msg  notify.Message
		want string
	}{
		{
			name: "down",
			msg: notify.Message{Event: notify.MonitorDown, Monitor: api, Status: "down", Text: "API is down: status 500",
				Reason: "status 500", Time: at, URL: "https://s.example/monitors/7"},
			want: `{"event":"monitor_down","monitor":{"id":7,"name":"API"},"status":"down","message":"API is down: status 500","reason":"status 500","time":"2026-01-02T03:04:05Z","url":"https://s.example/monitors/7"}`,
		},
		{
			name: "up",
			msg: notify.Message{Event: notify.MonitorUp, Monitor: api, Status: "up", Text: "API is up",
				Downtime: 90*time.Second + 500*time.Millisecond, Time: at},
			want: `{"event":"monitor_up","monitor":{"id":7,"name":"API"},"status":"up","message":"API is up","downtime_seconds":90,"time":"2026-01-02T03:04:05Z"}`,
		},
		{
			name: "test",
			msg:  notify.Message{Event: notify.Test, Text: "Test from Statusly", Time: at},
			want: `{"event":"test","monitor":null,"message":"Test from Statusly","time":"2026-01-02T03:04:05Z"}`,
		},
		{
			name: "maintenance",
			msg: notify.Message{Event: notify.MaintenanceStarted, Maintenance: &notify.Maintenance{ID: 3, Title: "Upgrade"},
				Text: "Maintenance started: Upgrade.", Time: at, URL: "https://s.example/maintenance"},
			want: `{"event":"maintenance_started","monitor":null,"maintenance":{"id":3,"title":"Upgrade"},"message":"Maintenance started: Upgrade.","time":"2026-01-02T03:04:05Z","url":"https://s.example/maintenance"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := receiver(t, http.StatusNoContent)
			if err := New("1.2.3").Send(context.Background(), config(t, Config{URL: srv.URL}), tt.msg); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if string(r.body) != tt.want {
				t.Errorf("body\n got %s\nwant %s", r.body, tt.want)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			if ua := r.header.Get("User-Agent"); ua != "Statusly/1.2.3" {
				t.Errorf("User-Agent = %q", ua)
			}
		})
	}
}

func TestSendHeaders(t *testing.T) {
	tests := []struct {
		name    string
		secret  string
		headers map[string]string
	}{
		{name: "signed", secret: "s3cret", headers: map[string]string{"Authorization": "Bearer x", "Content-Type": "text/plain"}},
		{name: "unsigned", headers: map[string]string{"X-Statusly-Signature": "forged", "User-Agent": "custom"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, got := receiver(t, http.StatusOK)
			cfg := config(t, Config{URL: srv.URL, Headers: tt.headers, Secret: tt.secret})
			msg := notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}
			if err := New("dev").Send(context.Background(), cfg, msg); err != nil {
				t.Fatal(err)
			}
			r := <-got
			sig := r.header.Get(SignatureHeader)
			if tt.secret == "" {
				if sig != "" {
					t.Errorf("signature %q without a secret", sig)
				}
			} else {
				mac := hmac.New(sha256.New, []byte(tt.secret))
				mac.Write(r.body)
				want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
				if !hmac.Equal([]byte(sig), []byte(want)) {
					t.Errorf("signature = %q, want %q", sig, want)
				}
			}
			for name, value := range tt.headers {
				want := value
				switch http.CanonicalHeaderKey(name) {
				case "Content-Type":
					want = "application/json"
				case SignatureHeader:
					continue
				}
				if v := r.header.Get(name); v != want {
					t.Errorf("%s = %q, want %q", name, v, want)
				}
			}
		})
	}
}

func TestSendFails(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "  database\n unavailable ", http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			t.Error("redirect was followed")
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(redirecting.Close)
	// A port nothing listens on: bind one, then close it.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	_ = l.Close()

	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "server error", url: failing.URL, want: "status 500: database unavailable"},
		{name: "redirect", url: redirecting.URL, want: "status 302"},
		{name: "unreachable", url: closed, want: "connection refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}
			err := New("dev").Send(context.Background(), config(t, Config{URL: tt.url}), msg)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.HasPrefix(err.Error(), tt.want) || strings.Contains(err.Error(), "\n") {
				t.Errorf("error = %q, want %q", err, tt.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		field string // "" for valid; "*" for an error not about one field
	}{
		{name: "minimal", raw: `{"url":"https://example.com/hook"}`},
		{name: "full", raw: `{"url":"http://example.com","headers":{"Authorization":"Bearer x"},"secret":"abc"}`},
		{name: "no url", raw: `{}`, field: "url"},
		{name: "bad url", raw: `{"url":"http://exa mple.com/%zz"}`, field: "url"},
		{name: "ftp", raw: `{"url":"ftp://example.com"}`, field: "url"},
		{name: "no host", raw: `{"url":"https:///path"}`, field: "url"},
		{name: "credentials", raw: `{"url":"https://user:pw@example.com"}`, field: "url"},
		{name: "long url", raw: `{"url":"https://example.com/` + strings.Repeat("a", 2048) + `"}`, field: "url"},
		{name: "bad header name", raw: `{"url":"https://example.com","headers":{"Bad Name":"x"}}`, field: "headers"},
		{name: "header line break", raw: `{"url":"https://example.com","headers":{"X":"a\r\nB: c"}}`, field: "headers"},
		{name: "long secret", raw: `{"url":"https://example.com","secret":"` + strings.Repeat("s", 257) + `"}`, field: "secret"},
		{name: "unknown setting", raw: `{"url":"https://example.com","method":"PUT"}`, field: "*"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := New("dev").Validate(json.RawMessage(tt.raw))
			var fields check.FieldErrors
			switch {
			case tt.field == "":
				if err != nil {
					t.Fatalf("error %v", err)
				}
			case err == nil:
				t.Fatal("no error")
			case tt.field == "*":
			case !errors.As(err, &fields) || fields[tt.field] == "":
				t.Fatalf("error %v, want one on %s", err, tt.field)
			}
		})
	}
}
