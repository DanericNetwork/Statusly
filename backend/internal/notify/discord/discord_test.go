package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// hookURL is a webhook URL as Discord hands it out.
const hookURL = "https://discord.com/api/webhooks/1234567890/tok_EN-abc"

// toServer sends every request to a test server, keeping its path, so the
// notifier can be pointed at a Discord URL.
type toServer struct{ target *url.URL }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = s.target.Scheme, s.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

type received struct {
	path   string
	query  string
	header http.Header
	body   []byte
}

// discord fakes Discord: answer gives the status and body of the nth
// request (from 1), and every request is recorded.
func discord(t *testing.T, answer func(n int) (int, string)) (*Notifier, chan received) {
	t.Helper()
	got := make(chan received, 10)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.URL.Path, r.URL.RawQuery, r.Header.Clone(), body}
		code, text := answer(int(n.Add(1)))
		w.WriteHeader(code)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	notifier := New("1.2.3")
	notifier.client.Transport = toServer{target}
	return notifier, got
}

func noContent(int) (int, string) { return http.StatusNoContent, "" }

func config(t *testing.T, c Config) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestSendGolden checks the JSON Discord gets against testdata/<name>.json.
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
			cfg:  Config{URL: hookURL, Username: "Statusly", Mention: "987654321012345678"},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: api, Reason: "status 500"},
			site: site,
		},
		{
			name: "up",
			cfg:  Config{URL: hookURL, Mention: Here},
			ev:   notify.Event{Kind: notify.MonitorUp, At: at, Monitor: api, DowntimeSeconds: 125},
			site: site,
		},
		{
			name: "test",
			cfg:  Config{URL: hookURL},
			ev:   notify.Event{Kind: notify.Test, At: at},
			site: site,
		},
		{
			// A name and a reason that look like mentions go in the embed
			// as they are; without a public URL there is no link.
			name: "down-no-link",
			cfg:  Config{URL: hookURL},
			ev: notify.Event{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 8, Name: "Web @everyone"},
				Reason: "<@&1> & <script>"},
			site: notify.Site{Name: "Statusly", Language: "nl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := discord(t, noContent)
			if err := n.Send(context.Background(), config(t, tt.cfg), notify.Render(tt.ev, tt.site)); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.path != "/api/webhooks/1234567890/tok_EN-abc" {
				t.Errorf("path = %q", r.path)
			}
			if ct := r.header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			if ua := r.header.Get("User-Agent"); ua != "Statusly/1.2.3" {
				t.Errorf("User-Agent = %q", ua)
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

func TestSendThread(t *testing.T) {
	n, got := discord(t, noContent)
	cfg := config(t, Config{URL: hookURL + "?thread_id=42"})
	if err := n.Send(context.Background(), cfg, notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if r := <-got; r.query != "thread_id=42" {
		t.Errorf("query = %q, want thread_id=42", r.query)
	}
}

func TestSendClips(t *testing.T) {
	n, got := discord(t, noContent)
	msg := notify.Message{Event: notify.MonitorDown, Status: "down", Monitor: &notify.Monitor{ID: 1, Name: strings.Repeat("n", 300)},
		Text: strings.Repeat("é", 5000), Time: time.Now()}
	if err := n.Send(context.Background(), config(t, Config{URL: hookURL}), msg); err != nil {
		t.Fatal(err)
	}
	var m message
	if err := json.Unmarshal((<-got).body, &m); err != nil {
		t.Fatal(err)
	}
	e := m.Embeds[0]
	if n := len([]rune(e.Title)); n != maxTitle || !strings.HasSuffix(e.Title, "…") {
		t.Errorf("title is %d characters, want %d ending in …", n, maxTitle)
	}
	if n := len([]rune(e.Description)); n != maxDescription || !strings.HasSuffix(e.Description, "…") {
		t.Errorf("description is %d characters, want %d ending in …", n, maxDescription)
	}
}

func TestSendRateLimited(t *testing.T) {
	limited := func(secs string) (int, string) {
		return http.StatusTooManyRequests, `{"message": "You are being rate limited.", "retry_after": ` + secs + `, "global": false}`
	}
	tests := []struct {
		name     string
		answer   func(n int) (int, string)
		requests int
		// wait is the RetryAfterError's wait; 0 means the send succeeds.
		wait time.Duration
	}{
		{
			name: "short wait, then sent",
			answer: func(n int) (int, string) {
				if n == 1 {
					return limited("0.05")
				}
				return http.StatusNoContent, ""
			},
			requests: 2,
		},
		{name: "long wait left to the outbox", answer: func(int) (int, string) { return limited("64.57") }, requests: 1, wait: 64570 * time.Millisecond},
		{name: "still limited after the last try", answer: func(int) (int, string) { return limited("0.01") }, requests: maxTries, wait: 10 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := discord(t, tt.answer)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := n.Send(ctx, config(t, Config{URL: hookURL}), notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()})
			if len(got) != tt.requests {
				t.Errorf("%d requests, want %d", len(got), tt.requests)
			}
			if tt.wait == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			ra, ok := errors.AsType[*notify.RetryAfterError](err)
			if !ok {
				t.Fatalf("error %v, want a RetryAfterError", err)
			}
			if ra.After != tt.wait {
				t.Errorf("After = %v, want %v", ra.After, tt.wait)
			}
			if !strings.HasPrefix(err.Error(), "status 429: rate limited by Discord") {
				t.Errorf("error = %q", err)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	tests := []struct {
		name   string
		header string
		body   string
		want   time.Duration
	}{
		{name: "body", body: `{"retry_after": 1.5}`, header: "9", want: 1500 * time.Millisecond},
		{name: "header", body: `<html>too many</html>`, header: "3", want: 3 * time.Second},
		{name: "neither", want: time.Second},
		{name: "zero", body: `{"retry_after": 0}`, want: time.Second},
		{name: "not a number", header: "NaN", want: time.Second},
		{name: "tiny", body: `{"retry_after": 0.0001}`, want: time.Millisecond},
		{name: "huge", body: `{"retry_after": 1e12}`, want: 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.header != "" {
				h.Set("Retry-After", tt.header)
			}
			if got := retryAfter(h, []byte(tt.body)); got != tt.want {
				t.Errorf("retryAfter = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSendFails(t *testing.T) {
	tests := []struct {
		name   string
		code   int
		answer string
		want   string
	}{
		{name: "unknown webhook", code: http.StatusNotFound, answer: `{"message": "Unknown Webhook", "code": 10015}`, want: "status 404: Unknown Webhook"},
		{name: "not JSON", code: http.StatusBadGateway, answer: "  bad\n gateway ", want: "status 502: bad gateway"},
		{name: "redirect", code: http.StatusFound, want: "status 302"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := discord(t, func(int) (int, string) { return tt.code, tt.answer })
			err := n.Send(context.Background(), config(t, Config{URL: hookURL}), notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()})
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if len(got) != 1 {
				t.Errorf("%d requests, want 1", len(got))
			}
		})
	}

	// A network error never repeats the URL, which holds the token.
	n := New("dev")
	n.client.Transport = toServer{&url.URL{Scheme: "http", Host: "127.0.0.1:1"}}
	err := n.Send(context.Background(), config(t, Config{URL: hookURL}), notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()})
	if err == nil || strings.Contains(err.Error(), "tok_EN-abc") {
		t.Errorf("error = %v, want one without the token", err)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		field string // "" for valid; "*" for an error not about one field
	}{
		{name: "minimal", raw: `{"url":"` + hookURL + `"}`},
		{name: "full", raw: `{"url":"https://discordapp.com/api/v10/webhooks/1/a_b-C","username":"Status bot","mention":"@here"}`},
		{name: "role", raw: `{"url":"` + hookURL + `","mention":"987654321012345678"}`},
		{name: "thread", raw: `{"url":"` + hookURL + `?thread_id=42"}`},
		{name: "canary", raw: `{"url":"https://canary.discord.com/api/webhooks/1/x"}`},
		{name: "no url", raw: `{}`, field: "url"},
		{name: "http", raw: `{"url":"http://discord.com/api/webhooks/1/x"}`, field: "url"},
		{name: "other host", raw: `{"url":"https://example.com/api/webhooks/1/x"}`, field: "url"},
		{name: "host lookalike", raw: `{"url":"https://discord.com.example.com/api/webhooks/1/x"}`, field: "url"},
		{name: "port", raw: `{"url":"https://discord.com:8443/api/webhooks/1/x"}`, field: "url"},
		{name: "no token", raw: `{"url":"https://discord.com/api/webhooks/1"}`, field: "url"},
		{name: "other path", raw: `{"url":"https://discord.com/channels/1/2"}`, field: "url"},
		{name: "credentials", raw: `{"url":"https://u:p@discord.com/api/webhooks/1/x"}`, field: "url"},
		{name: "other query", raw: `{"url":"` + hookURL + `?wait=true"}`, field: "url"},
		{name: "bad thread", raw: `{"url":"` + hookURL + `?thread_id=abc"}`, field: "url"},
		{name: "long url", raw: `{"url":"` + hookURL + strings.Repeat("a", 2048) + `"}`, field: "url"},
		{name: "long username", raw: `{"url":"` + hookURL + `","username":"` + strings.Repeat("u", 81) + `"}`, field: "username"},
		{name: "username discord", raw: `{"url":"` + hookURL + `","username":"My Discord bot"}`, field: "username"},
		{name: "username clyde", raw: `{"url":"` + hookURL + `","username":"clyde"}`, field: "username"},
		{name: "username spaces", raw: `{"url":"` + hookURL + `","username":" bot"}`, field: "username"},
		{name: "everyone", raw: `{"url":"` + hookURL + `","mention":"@everyone"}`, field: "mention"},
		{name: "role mention syntax", raw: `{"url":"` + hookURL + `","mention":"<@&123>"}`, field: "mention"},
		{name: "unknown setting", raw: `{"url":"` + hookURL + `","avatar":"x"}`, field: "*"},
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
			if err != nil && strings.Contains(err.Error(), "tok_EN-abc") {
				t.Errorf("error %q repeats the token", err)
			}
		})
	}
}
