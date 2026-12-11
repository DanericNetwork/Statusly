package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

type received struct {
	method string
	path   string
	header http.Header
	body   []byte
}

// server fakes an ntfy server that answers every request with code and
// text, and records the requests.
func server(t *testing.T, code int, text string) (string, chan received) {
	t.Helper()
	got := make(chan received, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.Method, r.URL.Path, r.Header.Clone(), body}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func config(t *testing.T, c Config) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestSendGolden checks the JSON ntfy gets against testdata/<name>.json.
// Run with -update to rewrite the files after a deliberate change.
func TestSendGolden(t *testing.T) {
	at := time.Date(2026, 1, 2, 4, 4, 5, 0, time.FixedZone("CET", 3600))
	api := &notify.Monitor{ID: 7, Name: "API"}
	site := notify.Site{Name: "Statusly", Language: "en", PublicURL: "https://status.example.com"}
	tests := []struct {
		name string
		cfg  Config
		ev   notify.Event
		site notify.Site
		// auth is the Authorization header ntfy should get.
		auth string
	}{
		{
			name: "down",
			cfg:  Config{Topic: "alerts", Token: "tk_abc123", DownPriority: new(5), Tags: []string{"prod", "eu"}},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: api, Reason: "status 500"},
			site: site,
			auth: "Bearer tk_abc123",
		},
		{
			name: "up",
			cfg:  Config{Topic: "alerts", Username: "ops", Password: "pa:ss", UpPriority: new(2), Click: "https://grafana.example.com/d/api"},
			ev:   notify.Event{Kind: notify.MonitorUp, At: at, Monitor: api, DowntimeSeconds: 125},
			site: site,
			auth: "Basic b3BzOnBhOnNz",
		},
		{
			name: "test",
			cfg:  Config{Topic: "alerts", Tags: []string{"statusly"}},
			ev:   notify.Event{Kind: notify.Test, At: at},
			site: site,
		},
		{
			// The default priorities; without a public URL there is no link.
			name: "down-defaults",
			cfg:  Config{Topic: "alerts"},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 8, Name: "Web"}, Reason: "<timeout> & more"},
			site: notify.Site{Name: "Statusly", Language: "nl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, got := server(t, http.StatusOK, `{"id":"x"}`)
			tt.cfg.Server = url
			if err := New("1.2.3").Send(context.Background(), config(t, tt.cfg), notify.Render(tt.ev, tt.site)); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.method != http.MethodPost || r.path != "/" {
				t.Errorf("request %s %s, want POST /", r.method, r.path)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			if ua := r.header.Get("User-Agent"); ua != "Statusly/1.2.3" {
				t.Errorf("User-Agent = %q", ua)
			}
			if auth := r.header.Get("Authorization"); auth != tt.auth {
				t.Errorf("Authorization = %q, want %q", auth, tt.auth)
			}
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, r.body, "", "  "); err != nil {
				t.Fatalf("body is not JSON: %v\n%s", err, r.body)
			}
			pretty.WriteByte('\n')
			golden := filepath.Join("testdata", tt.name+".json")
			if *update {
				if err := os.WriteFile(golden, pretty.Bytes(), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(pretty.Bytes(), want) {
				t.Errorf("body differs from %s\n got %s\nwant %s", golden, pretty.Bytes(), want)
			}
		})
	}
}

// Messages are published to the server's root, also when it is served
// under a path.
func TestEndpoint(t *testing.T) {
	tests := []struct{ server, want string }{
		{"", "https://ntfy.sh/"},
		{"https://ntfy.example.com", "https://ntfy.example.com/"},
		{"https://example.com/ntfy/", "https://example.com/ntfy/"},
		{"http://10.0.0.5:8080/push", "http://10.0.0.5:8080/push/"},
	}
	for _, tt := range tests {
		if got := endpoint(Config{Server: tt.server}); got != tt.want {
			t.Errorf("endpoint(%q) = %q, want %q", tt.server, got, tt.want)
		}
	}
}

func TestSendFails(t *testing.T) {
	tests := []struct {
		name   string
		code   int
		answer string
		want   string
	}{
		{
			name: "unauthorized", code: http.StatusForbidden,
			answer: `{"code":40301,"http":403,"error":"forbidden","link":"https://ntfy.sh/docs/publish/#authentication"}`,
			want:   "status 403: forbidden",
		},
		{name: "not JSON", code: http.StatusBadGateway, answer: "  bad\n gateway ", want: "status 502: bad gateway"},
		{name: "redirect", code: http.StatusFound, want: "status 302"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, got := server(t, tt.code, tt.answer)
			err := New("dev").Send(context.Background(), config(t, Config{Server: url, Topic: "alerts", Token: "tk_secret"}),
				notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()})
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if len(got) != 1 {
				t.Errorf("%d requests, want 1", len(got))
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
		{name: "minimal", raw: `{"topic":"alerts"}`},
		{
			name: "full",
			raw: `{"server":"https://ntfy.example.com/","topic":"my_Alerts-1","token":"tk_abc","down_priority":5,"up_priority":1,` +
				`"tags":["warning","prod"],"click":"https://example.com/x?y=1"}`,
		},
		{name: "basic auth", raw: `{"topic":"alerts","username":"ops@example.com","password":"p a:ss"}`},
		{name: "server under a path", raw: `{"server":"http://10.0.0.5:8080/ntfy","topic":"alerts"}`},
		{name: "no topic", raw: `{}`, field: "topic"},
		{name: "topic with a slash", raw: `{"topic":"a/b"}`, field: "topic"},
		{name: "long topic", raw: `{"topic":"` + strings.Repeat("t", 65) + `"}`, field: "topic"},
		{name: "server not http", raw: `{"server":"ftp://ntfy.example.com","topic":"alerts"}`, field: "server"},
		{name: "server without host", raw: `{"server":"https://","topic":"alerts"}`, field: "server"},
		{name: "server with query", raw: `{"server":"https://ntfy.example.com/?auth=x","topic":"alerts"}`, field: "server"},
		{name: "server with credentials", raw: `{"server":"https://u:p@ntfy.example.com","topic":"alerts"}`, field: "server"},
		{name: "token and username", raw: `{"topic":"alerts","token":"tk_a","username":"ops","password":"x"}`, field: "token"},
		{name: "token with a space", raw: `{"topic":"alerts","token":"tk a"}`, field: "token"},
		{name: "long token", raw: `{"topic":"alerts","token":"` + strings.Repeat("t", 257) + `"}`, field: "token"},
		{name: "username without password", raw: `{"topic":"alerts","username":"ops"}`, field: "password"},
		{name: "password without username", raw: `{"topic":"alerts","password":"x"}`, field: "username"},
		{name: "username with a colon", raw: `{"topic":"alerts","username":"a:b","password":"x"}`, field: "username"},
		{name: "priority too low", raw: `{"topic":"alerts","down_priority":0}`, field: "down_priority"},
		{name: "priority too high", raw: `{"topic":"alerts","up_priority":6}`, field: "up_priority"},
		{name: "priority not a number", raw: `{"topic":"alerts","up_priority":"high"}`, field: "up_priority"},
		{name: "empty tag", raw: `{"topic":"alerts","tags":[" "]}`, field: "tags"},
		{name: "long tag", raw: `{"topic":"alerts","tags":["` + strings.Repeat("t", 41) + `"]}`, field: "tags"},
		{name: "too many tags", raw: `{"topic":"alerts","tags":[` + strings.Repeat(`"t",`, 20) + `"t"]}`, field: "tags"},
		{name: "click not http", raw: `{"topic":"alerts","click":"javascript:alert(1)"}`, field: "click"},
		{name: "unknown setting", raw: `{"topic":"alerts","icon":"x"}`, field: "*"},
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
