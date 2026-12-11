package slack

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

// hookURL is an incoming webhook URL as Slack hands it out.
const hookURL = "https://hooks.slack.com/services/T0123ABCD/B0456EFGH/tokENabc123"

// toServer sends every request to a test server, keeping its path, so the
// notifier can be pointed at a Slack URL.
type toServer struct{ target *url.URL }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = s.target.Scheme, s.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

type received struct {
	path   string
	header http.Header
	body   []byte
}

// reply is a fake Slack answer: status, Retry-After header and body.
type reply struct {
	code       int
	retryAfter string
	body       string
}

// slack fakes Slack: answer gives the reply to the nth request (from 1),
// and every request is recorded.
func slack(t *testing.T, answer func(n int) reply) (*Notifier, chan received) {
	t.Helper()
	got := make(chan received, 10)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.URL.Path, r.Header.Clone(), body}
		a := answer(int(n.Add(1)))
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.WriteHeader(a.code)
		_, _ = io.WriteString(w, a.body)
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

func ok(int) reply { return reply{code: http.StatusOK, body: "ok"} }

func config(t *testing.T, c Config) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var testMsg = notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}

// TestSendGolden checks the JSON Slack gets against testdata/<name>.json.
// Run with -update to rewrite the files after a deliberate change.
func TestSendGolden(t *testing.T) {
	at := time.Date(2026, 1, 2, 4, 4, 5, 0, time.FixedZone("CET", 3600))
	api := &notify.Monitor{ID: 7, Name: "API"}
	site := notify.Site{Name: "Statusly", Language: "en", PublicURL: "https://status.example.com"}
	tests := []struct {
		name string
		ev   notify.Event
		site notify.Site
	}{
		{name: "down", ev: notify.Event{Kind: notify.MonitorDown, At: at, Monitor: api, Reason: "status 500"}, site: site},
		{name: "up", ev: notify.Event{Kind: notify.MonitorUp, At: at, Monitor: api, DowntimeSeconds: 125}, site: site},
		{name: "test", ev: notify.Event{Kind: notify.Test, At: at}, site: site},
		{
			// A name and a reason that look like mentions stay plain text,
			// and are escaped in the notification text; without a public
			// URL there is no button. The labels follow the language.
			name: "up-no-link",
			ev: notify.Event{Kind: notify.MonitorUp, At: at, Monitor: &notify.Monitor{ID: 8, Name: "Web <!channel>"},
				DowntimeSeconds: 3600},
			site: notify.Site{Name: "Statusly", Language: "nl"},
		},
		{
			name: "down-mentions",
			ev: notify.Event{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 9, Name: "DB"},
				Reason: "<!here> & <@U123>"},
			site: notify.Site{Name: "Statusly", Language: "de", PublicURL: "https://status.example.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := slack(t, ok)
			if err := n.Send(context.Background(), config(t, Config{URL: hookURL}), notify.Render(tt.ev, tt.site)); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.path != "/services/T0123ABCD/B0456EFGH/tokENabc123" {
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

func TestSendClips(t *testing.T) {
	n, got := slack(t, ok)
	msg := notify.Message{Event: notify.MonitorUp, Status: "up", Monitor: &notify.Monitor{ID: 1, Name: strings.Repeat("n", 300)},
		Text: strings.Repeat("é", 5000), DowntimeText: "Downtime: 1 second", LinkText: "Open the monitor",
		URL: "https://status.example.com/" + strings.Repeat("x", maxButtonURL), Time: time.Now()}
	if err := n.Send(context.Background(), config(t, Config{URL: hookURL}), msg); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Text   string
		Blocks []struct {
			Type string
			Text struct{ Text string }
		}
	}
	if err := json.Unmarshal((<-got).body, &m); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what string
		s    string
		max  int
	}{
		{"text", m.Text, maxText},
		{"header", m.Blocks[0].Text.Text, maxHeader},
		{"section", m.Blocks[1].Text.Text, maxText},
	} {
		if n := len([]rune(c.s)); n != c.max || !strings.HasSuffix(c.s, "…") {
			t.Errorf("%s is %d characters, want %d ending in …", c.what, n, c.max)
		}
	}
	// A URL too long for a button leaves the button out.
	if len(m.Blocks) != 3 || m.Blocks[2].Type != "context" {
		t.Errorf("blocks %+v, want header, section and context", m.Blocks)
	}
}

func TestSendRateLimited(t *testing.T) {
	limited := func(secs string) reply {
		return reply{code: http.StatusTooManyRequests, retryAfter: secs, body: "rate_limited"}
	}
	tests := []struct {
		name     string
		answer   func(n int) reply
		requests int
		// wait is the RetryAfterError's wait; 0 means the send succeeds.
		wait time.Duration
	}{
		{
			name: "short wait, then sent",
			answer: func(n int) reply {
				if n == 1 {
					return limited("0.05")
				}
				return ok(n)
			},
			requests: 2,
		},
		{name: "long wait left to the outbox", answer: func(int) reply { return limited("30") }, requests: 1, wait: 30 * time.Second},
		{name: "no Retry-After", answer: func(int) reply { return limited("") }, requests: maxTries, wait: time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := slack(t, tt.answer)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := n.Send(ctx, config(t, Config{URL: hookURL}), testMsg)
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
			if !strings.HasPrefix(err.Error(), "status 429: rate limited by Slack") {
				t.Errorf("error = %q", err)
			}
		})
	}
}

func TestSendFails(t *testing.T) {
	tests := []struct {
		name   string
		answer reply
		want   string
	}{
		{name: "webhook removed", answer: reply{code: http.StatusNotFound, body: "no_service"}, want: "status 404: no_service"},
		{name: "archived", answer: reply{code: http.StatusGone, body: "channel_is_archived"}, want: "status 410: channel_is_archived"},
		{name: "redirect", answer: reply{code: http.StatusFound}, want: "status 302"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := slack(t, func(int) reply { return tt.answer })
			err := n.Send(context.Background(), config(t, Config{URL: hookURL}), testMsg)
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
	err := n.Send(context.Background(), config(t, Config{URL: hookURL}), testMsg)
	if err == nil || strings.Contains(err.Error(), "tokENabc123") {
		t.Errorf("error = %v, want one without the token", err)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		field string // "" for valid; "*" for an error not about one field
	}{
		{name: "valid", raw: `{"url":"` + hookURL + `"}`},
		{name: "govslack", raw: `{"url":"https://hooks.slack-gov.com/services/T1/B2/abc"}`},
		{name: "no url", raw: `{}`, field: "url"},
		{name: "blank url", raw: `{"url":"  "}`, field: "url"},
		{name: "http", raw: `{"url":"http://hooks.slack.com/services/T1/B2/abc"}`, field: "url"},
		{name: "other host", raw: `{"url":"https://example.com/services/T1/B2/abc"}`, field: "url"},
		{name: "host lookalike", raw: `{"url":"https://hooks.slack.com.example.com/services/T1/B2/abc"}`, field: "url"},
		{name: "port", raw: `{"url":"https://hooks.slack.com:8443/services/T1/B2/abc"}`, field: "url"},
		{name: "no token", raw: `{"url":"https://hooks.slack.com/services/T1/B2"}`, field: "url"},
		{name: "workflow webhook", raw: `{"url":"https://hooks.slack.com/workflows/T1/A2/3/abc"}`, field: "url"},
		{name: "credentials", raw: `{"url":"https://u:p@hooks.slack.com/services/T1/B2/abc"}`, field: "url"},
		{name: "query", raw: `{"url":"` + hookURL + `?x=1"}`, field: "url"},
		{name: "fragment", raw: `{"url":"` + hookURL + `#x"}`, field: "url"},
		{name: "long url", raw: `{"url":"` + hookURL + strings.Repeat("a", maxURL) + `"}`, field: "url"},
		{name: "unknown setting", raw: `{"url":"` + hookURL + `","channel":"#ops"}`, field: "*"},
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
			if err != nil && strings.Contains(err.Error(), "tokENabc123") {
				t.Errorf("error %q repeats the token", err)
			}
		})
	}
}
