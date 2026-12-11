package gotify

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

// token is an application token as Gotify 3 makes them (older versions
// make 15 characters starting with A, such as "AbCdEf.gh-ij_kl").
const token = "gtfya.Qm9ndXNUb2tlbkZvclRlc3RzT25seQ-_x"

type received struct {
	method string
	path   string
	query  string
	header http.Header
	body   []byte
}

// server fakes a Gotify server that answers every request with code and
// text, and records the requests.
func server(t *testing.T, code int, text string) (string, chan received) {
	t.Helper()
	got := make(chan received, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), body}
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

// TestSendGolden checks the JSON Gotify gets against testdata/<name>.json.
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
	}{
		{
			name: "down",
			cfg:  Config{Token: token, DownPriority: new(10)},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: api, Reason: "status 500"},
			site: site,
		},
		{
			name: "up",
			cfg:  Config{Token: token, UpPriority: new(0)},
			ev:   notify.Event{Kind: notify.MonitorUp, At: at, Monitor: api, DowntimeSeconds: 125},
			site: site,
		},
		{
			name: "test",
			cfg:  Config{Token: token},
			ev:   notify.Event{Kind: notify.Test, At: at},
			site: site,
		},
		{
			// The default priorities; without a public URL there is no link.
			name: "down-defaults",
			cfg:  Config{Token: token},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 8, Name: "Web"}, Reason: "<timeout> & more"},
			site: notify.Site{Name: "Statusly", Language: "nl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, got := server(t, http.StatusOK, `{"id":1}`)
			tt.cfg.Server = url
			if err := New("1.2.3").Send(context.Background(), config(t, tt.cfg), notify.Render(tt.ev, tt.site)); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.method != http.MethodPost || r.path != "/message" || r.query != "" {
				t.Errorf("request %s %s?%s, want POST /message", r.method, r.path, r.query)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			if ua := r.header.Get("User-Agent"); ua != "Statusly/1.2.3" {
				t.Errorf("User-Agent = %q", ua)
			}
			if key := r.header.Get(TokenHeader); key != token {
				t.Errorf("%s = %q, want %q", TokenHeader, key, token)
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

// A server under a path gets the message under that path.
func TestSendUnderPath(t *testing.T) {
	url, got := server(t, http.StatusOK, `{"id":1}`)
	cfg := config(t, Config{Server: url + "/gotify/", Token: token})
	if err := New("dev").Send(context.Background(), cfg, notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; r.path != "/gotify/message" {
		t.Errorf("path = %q, want /gotify/message", r.path)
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
			name: "unauthorized", code: http.StatusUnauthorized,
			answer: `{"error":"Unauthorized","errorCode":401,"errorDescription":"you need to provide a valid access token or user credentials to access this api"}`,
			want:   "status 401: you need to provide a valid access token or user credentials to access this api",
		},
		{name: "error only", code: http.StatusBadRequest, answer: `{"error":"Bad Request","errorCode":400}`, want: "status 400: Bad Request"},
		{name: "not JSON", code: http.StatusBadGateway, answer: "  bad\n gateway ", want: "status 502: bad gateway"},
		{name: "redirect", code: http.StatusFound, want: "status 302"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, got := server(t, tt.code, tt.answer)
			err := New("dev").Send(context.Background(), config(t, Config{Server: url, Token: token}),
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
		{name: "minimal", raw: `{"server":"https://gotify.example.com","token":"` + token + `"}`},
		{name: "full", raw: `{"server":"http://10.0.0.5:8080/gotify/","token":"` + token + `","down_priority":10,"up_priority":0}`},
		{name: "no server", raw: `{"token":"` + token + `"}`, field: "server"},
		{name: "server not http", raw: `{"server":"ws://gotify.example.com","token":"` + token + `"}`, field: "server"},
		{name: "server without host", raw: `{"server":"https:///x","token":"` + token + `"}`, field: "server"},
		{name: "server with token in query", raw: `{"server":"https://gotify.example.com/?token=` + token + `","token":"` + token + `"}`, field: "server"},
		{name: "server with credentials", raw: `{"server":"https://u:p@gotify.example.com","token":"` + token + `"}`, field: "server"},
		{name: "long server", raw: `{"server":"https://gotify.example.com/` + strings.Repeat("a", 2048) + `","token":"` + token + `"}`, field: "server"},
		{name: "no token", raw: `{"server":"https://gotify.example.com"}`, field: "token"},
		{name: "token with a space", raw: `{"server":"https://gotify.example.com","token":"Ab c"}`, field: "token"},
		{name: "long token", raw: `{"server":"https://gotify.example.com","token":"` + strings.Repeat("t", 257) + `"}`, field: "token"},
		{name: "priority too low", raw: `{"server":"https://gotify.example.com","token":"` + token + `","down_priority":-1}`, field: "down_priority"},
		{name: "priority too high", raw: `{"server":"https://gotify.example.com","token":"` + token + `","up_priority":11}`, field: "up_priority"},
		{name: "unknown setting", raw: `{"server":"https://gotify.example.com","token":"` + token + `","app":"x"}`, field: "*"},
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
			if err != nil && strings.Contains(err.Error(), token) {
				t.Errorf("error %q repeats the token", err)
			}
		})
	}
}
