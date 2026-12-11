package telegram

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

// botToken is a token as @BotFather hands it out.
const botToken = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"

// toServer sends every request to a test server, keeping its path, so the
// notifier can be pointed at the Bot API's URL.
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

// telegram fakes the Bot API: answer gives the status and body of the nth
// request (from 1), and every request is recorded.
func telegram(t *testing.T, answer func(n int) (int, string)) (*Notifier, chan received) {
	t.Helper()
	got := make(chan received, 10)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.URL.Path, r.Header.Clone(), body}
		code, text := answer(int(n.Add(1)))
		w.Header().Set("Content-Type", "application/json")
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

// saved reads a Bot API answer saved in testdata/answers, with the status
// it came with: its error_code, or 200.
func saved(t *testing.T, name string) (int, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "answers", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		ErrorCode int `json:"error_code"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if a.ErrorCode == 0 {
		return http.StatusOK, string(raw)
	}
	return a.ErrorCode, string(raw)
}

func config(t *testing.T, c Config) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var testMessage = notify.Message{Event: notify.Test, Text: "hi", Time: time.Now()}

// TestSendGolden checks the JSON Telegram gets against
// testdata/<name>.json. Run with -update to rewrite the files after a
// deliberate change.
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
			cfg:  Config{BotToken: botToken, ChatID: "-1001234567890", MessageThreadID: new(int64(42)), Silent: true},
			ev:   notify.Event{Kind: notify.MonitorDown, At: at, Monitor: api, Reason: "status 500"},
			site: site,
		},
		{
			name: "up",
			cfg:  Config{BotToken: botToken, ChatID: "@statusly_ops"},
			ev:   notify.Event{Kind: notify.MonitorUp, At: at, Monitor: api, DowntimeSeconds: 125},
			site: site,
		},
		{
			name: "test",
			cfg:  Config{BotToken: botToken, ChatID: "42"},
			ev:   notify.Event{Kind: notify.Test, At: at},
			site: site,
		},
		{
			// Markup in a name or a reason is escaped; without a public
			// URL there is no link.
			name: "down-no-link",
			cfg:  Config{BotToken: botToken, ChatID: "42"},
			ev: notify.Event{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 8, Name: `Web <b>"&"</b>`},
				Reason: "<script>alert(1)</script> & co"},
			site: notify.Site{Name: "Statusly", Language: "nl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := telegram(t, func(int) (int, string) { return saved(t, "sent") })
			if err := n.Send(context.Background(), config(t, tt.cfg), notify.Render(tt.ev, tt.site)); err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.path != "/bot"+botToken+"/sendMessage" {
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

// A long name or text is clipped so the parsed text stays under
// Telegram's 4096 characters.
func TestSendClips(t *testing.T) {
	n, got := telegram(t, func(int) (int, string) { return saved(t, "sent") })
	msg := notify.Message{Event: notify.MonitorDown, Status: "down", Monitor: &notify.Monitor{ID: 1, Name: strings.Repeat("n", 300)},
		Text: strings.Repeat("é", 5000), Time: time.Now()}
	if err := n.Send(context.Background(), config(t, Config{BotToken: botToken, ChatID: "42"}), msg); err != nil {
		t.Fatal(err)
	}
	var m message
	if err := json.Unmarshal((<-got).body, &m); err != nil {
		t.Fatal(err)
	}
	name, text, ok := strings.Cut(m.Text, "\n")
	if !ok {
		t.Fatalf("text %q has no line break", m.Text)
	}
	if want := "<b>" + strings.Repeat("n", maxName-1) + "…</b>"; name != want {
		t.Errorf("name line is %d characters, want %d ending in …", len([]rune(name)), len([]rune(want)))
	}
	if c := len([]rune(text)); c != maxText || !strings.HasSuffix(text, "…") {
		t.Errorf("text is %d characters, want %d ending in …", c, maxText)
	}
}

func TestSendRateLimited(t *testing.T) {
	limited := func(secs string) (int, string) {
		return http.StatusTooManyRequests, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after ` + secs +
			`","parameters":{"retry_after":` + secs + `}}`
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
					return limited("1")
				}
				return saved(t, "sent")
			},
			requests: 2,
		},
		{name: "long wait left to the outbox", answer: func(int) (int, string) { return saved(t, "too-many-requests") }, requests: 1, wait: 35 * time.Second},
		{name: "no wait given", answer: func(int) (int, string) { return http.StatusTooManyRequests, `{"ok":false}` }, requests: maxTries, wait: time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, got := telegram(t, tt.answer)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := n.Send(ctx, config(t, Config{BotToken: botToken, ChatID: "42"}), testMessage)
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
			if !strings.HasPrefix(err.Error(), "status 429: rate limited by Telegram") {
				t.Errorf("error = %q", err)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	tests := []struct {
		name string
		body string
		want time.Duration
	}{
		{name: "given", body: `{"parameters":{"retry_after":3}}`, want: 3 * time.Second},
		{name: "none", body: `{"ok":false}`, want: time.Second},
		{name: "zero", body: `{"parameters":{"retry_after":0}}`, want: time.Second},
		{name: "not JSON", body: `<html>too many</html>`, want: time.Second},
		{name: "huge", body: `{"parameters":{"retry_after":1000000}}`, want: 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retryAfter([]byte(tt.body)); got != tt.want {
				t.Errorf("retryAfter = %v, want %v", got, tt.want)
			}
		})
	}
}

// A failed send says what Telegram said: its description.
func TestSendFails(t *testing.T) {
	tests := []struct {
		answer string // a saved answer in testdata/answers
		want   string
	}{
		{answer: "unauthorized", want: "status 401: Unauthorized"},
		{answer: "not-found", want: "status 404: Not Found"},
		{answer: "chat-not-found", want: "status 400: Bad Request: chat not found"},
		{answer: "thread-not-found", want: "status 400: Bad Request: message thread not found"},
		{answer: "bot-kicked", want: "status 403: Forbidden: bot was kicked from the supergroup chat"},
	}
	for _, tt := range tests {
		t.Run(tt.answer, func(t *testing.T) {
			n, got := telegram(t, func(int) (int, string) { return saved(t, tt.answer) })
			err := n.Send(context.Background(), config(t, Config{BotToken: botToken, ChatID: "42"}), testMessage)
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			if len(got) != 1 {
				t.Errorf("%d requests, want 1", len(got))
			}
		})
	}
}

// No error repeats the token: not a network error, and not an answer
// that isn't Telegram's and echoes the path.
func TestSendHidesToken(t *testing.T) {
	n, _ := telegram(t, func(int) (int, string) {
		return http.StatusBadGateway, "no upstream for /bot" + botToken + "/sendMessage"
	})
	err := n.Send(context.Background(), config(t, Config{BotToken: botToken, ChatID: "42"}), testMessage)
	if err == nil || err.Error() != "status 502: no upstream for /bot…/sendMessage" {
		t.Errorf("error = %v", err)
	}

	n = New("dev")
	n.client.Transport = toServer{&url.URL{Scheme: "http", Host: "127.0.0.1:1"}}
	err = n.Send(context.Background(), config(t, Config{BotToken: botToken, ChatID: "42"}), testMessage)
	if err == nil || strings.Contains(err.Error(), botToken) {
		t.Errorf("error = %v, want one without the token", err)
	}
}

func TestValidate(t *testing.T) {
	tok := `"bot_token":"` + botToken + `"`
	tests := []struct {
		name  string
		raw   string
		field string // "" for valid; "*" for an error not about one field
	}{
		{name: "minimal", raw: `{` + tok + `,"chat_id":"-1001234567890"}`},
		{name: "full", raw: `{` + tok + `,"chat_id":"-1001234567890","message_thread_id":42,"silent":true}`},
		{name: "private chat", raw: `{` + tok + `,"chat_id":"123456789"}`},
		{name: "channel username", raw: `{` + tok + `,"chat_id":"@statusly_ops"}`},
		{name: "no token", raw: `{"chat_id":"42"}`, field: "bot_token"},
		{name: "token without id", raw: `{"bot_token":"AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw","chat_id":"42"}`, field: "bot_token"},
		{name: "token with a path", raw: `{"bot_token":"123:AAHdqTcvCH1vGWJxfSeofSAs0K5/../x","chat_id":"42"}`, field: "bot_token"},
		{name: "token with spaces", raw: `{"bot_token":" ` + botToken + `","chat_id":"42"}`, field: "bot_token"},
		{name: "no chat", raw: `{` + tok + `}`, field: "chat_id"},
		{name: "chat link", raw: `{` + tok + `,"chat_id":"https://t.me/statusly_ops"}`, field: "chat_id"},
		{name: "short username", raw: `{` + tok + `,"chat_id":"@ops"}`, field: "chat_id"},
		{name: "chat as a number", raw: `{` + tok + `,"chat_id":42}`, field: "*"},
		{name: "thread zero", raw: `{` + tok + `,"chat_id":"42","message_thread_id":0}`, field: "message_thread_id"},
		{name: "thread negative", raw: `{` + tok + `,"chat_id":"42","message_thread_id":-1}`, field: "message_thread_id"},
		{name: "unknown setting", raw: `{` + tok + `,"chat_id":"42","parse_mode":"Markdown"}`, field: "*"},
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
			if err != nil && strings.Contains(err.Error(), "AAHdqTcvCH1vGWJxfSeofSAs0K5") {
				t.Errorf("error %q repeats the token", err)
			}
		})
	}
}
