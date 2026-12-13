package events

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// env is the events route and the auth routes on a fresh database, with a
// running hub.
type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	hub  *Hub
	srv  *httptest.Server
	// stopHub stops the hub and waits for Run to return.
	stopHub func()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, pool: dbtest.EmptyDB(t)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	e.hub = New(e.pool, discard)
	e.hub.keepAlive = 50 * time.Millisecond
	e.hub.retryDelay = 20 * time.Millisecond

	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), e.hub.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.hub.Run(ctx)
	}()
	e.stopHub = func() { cancel(); <-done }
	t.Cleanup(e.stopHub)
	e.eventually("the hub listens", func() bool { return e.hub.isListening() })
	return e
}

func (h *Hub) isListening() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listening
}

// eventually fails the test when ok stays false for 5 seconds.
func (e *env) eventually(what string, ok func() bool) {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) notify(channel, payload string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), "SELECT pg_notify($1, $2)", channel, payload); err != nil {
		e.t.Fatal(err)
	}
}

// browser is a cookie jar with a CSRF token.
type browser struct {
	e      *env
	client *http.Client
	csrf   string
}

// signedIn signs up a new account in a fresh browser.
func (e *env) signedIn(email string) *browser {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{e: e, client: &http.Client{Jar: jar}}
	b.csrf = b.call(http.MethodGet, "/api/auth/csrf", nil)["csrf_token"].(string)
	b.csrf = b.call(http.MethodPost, "/api/auth/signup", map[string]string{"email": email, "password": "correct horse battery"})["csrf_token"].(string)
	return b
}

func (b *browser) call(method, path string, body any) map[string]any {
	b.e.t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(b.e.t.Context(), method, b.e.srv.URL+path, bytes.NewReader(raw))
	if err != nil {
		b.e.t.Fatal(err)
	}
	req.Header.Set(auth.CSRFHeader, b.csrf)
	res, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		b.e.t.Fatalf("%s %s: %d", method, path, res.StatusCode)
	}
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out
}

// stream is an open GET /api/events. messages gets each message without
// its closing blank line, and is closed when the stream ends.
type stream struct {
	t        *testing.T
	res      *http.Response
	messages chan string
	close    context.CancelFunc
}

func (b *browser) stream() *stream {
	b.e.t.Helper()
	ctx, cancel := context.WithCancel(b.e.t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.e.srv.URL+"/api/events", http.NoBody)
	if err != nil {
		b.e.t.Fatal(err)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	s := &stream{t: b.e.t, res: res, messages: make(chan string, 16), close: cancel}
	b.e.t.Cleanup(func() { cancel(); res.Body.Close() })
	go func() {
		defer close(s.messages)
		r := bufio.NewReader(res.Body)
		var msg strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\n" {
				s.messages <- strings.TrimSuffix(msg.String(), "\n")
				msg.Reset()
				continue
			}
			msg.WriteString(line)
		}
	}()
	return s
}

// next returns the next message other than a keep-alive within a second,
// the time a browser may wait for an update.
func (s *stream) next() string {
	s.t.Helper()
	timeout := time.After(time.Second)
	for {
		select {
		case msg, ok := <-s.messages:
			if !ok {
				s.t.Fatal("the stream ended")
			}
			if msg != ": keep-alive" {
				return msg
			}
		case <-timeout:
			s.t.Fatal("no message within a second")
		}
	}
}

// ends fails the test unless the stream ends within a second.
func (s *stream) ends() {
	s.t.Helper()
	timeout := time.After(time.Second)
	for {
		select {
		case _, ok := <-s.messages:
			if !ok {
				return
			}
		case <-timeout:
			s.t.Fatal("the stream is still open")
		}
	}
}

// Acceptance: a committed result reaches every open stream within a
// second; a rolled-back one and other channels reach none.
func TestStreamDeliversCommittedNotifications(t *testing.T) {
	e := newEnv(t)
	ada, bob := e.signedIn("ada@example.com"), e.signedIn("bob@example.com")
	streams := []*stream{ada.stream(), bob.stream()}
	for _, s := range streams {
		if s.res.StatusCode != http.StatusOK || s.res.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("answer %d %q", s.res.StatusCode, s.res.Header.Get("Content-Type"))
		}
		if got := s.next(); got != ": connected" {
			t.Fatalf("first message %q", got)
		}
	}

	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT pg_notify('check_result', '{"rolled":"back"}')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.notify("monitors_changed", "1")
	e.notify("check_result", `{"monitor_id":1,"status":"up"}`)
	e.notify("monitor_state", `{"monitor_id":1,"to":"up"}`)

	for _, s := range streams {
		if got, want := s.next(), "event: check_result\ndata: {\"monitor_id\":1,\"status\":\"up\"}"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got, want := s.next(), "event: monitor_state\ndata: {\"monitor_id\":1,\"to\":\"up\"}"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestStreamNeedsSession(t *testing.T) {
	e := newEnv(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/api/events", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", res.StatusCode)
	}
}

// An idle stream gets keep-alives; signing out ends it at the next one.
func TestKeepAliveAndSignOut(t *testing.T) {
	e := newEnv(t)
	ada := e.signedIn("ada@example.com")
	s := ada.stream()
	s.next() // connected
	timeout := time.After(time.Second)
	for got := ""; got != ": keep-alive"; {
		select {
		case got = <-s.messages:
		case <-timeout:
			t.Fatal("no keep-alive")
		}
	}

	ada.call(http.MethodPost, "/api/auth/logout", nil)
	s.ends()
	e.eventually("the stream is freed", func() bool { return e.hub.open() == 0 })
}

// Acceptance: closing the tab frees its stream, and the handler returns.
func TestClosingFreesStream(t *testing.T) {
	e := newEnv(t)
	ada := e.signedIn("ada@example.com")
	s := ada.stream()
	s.next() // connected
	if n := e.hub.open(); n != 1 {
		t.Fatalf("%d streams open, want 1", n)
	}
	s.close()
	e.eventually("the stream is freed", func() bool { return e.hub.open() == 0 })
}

// Losing the listener ends every stream, since they miss events until it
// is back; new streams get events again once it is.
func TestListenerLost(t *testing.T) {
	e := newEnv(t)
	ada := e.signedIn("ada@example.com")
	s := ada.stream()
	s.next() // connected
	if _, err := e.pool.Exec(t.Context(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = current_database() AND query LIKE 'LISTEN%' AND pid <> pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	s.ends()

	e.eventually("the hub listens again", e.hub.isListening)
	s = ada.stream()
	s.next() // connected
	e.notify("check_result", `{"monitor_id":2}`)
	if got, want := s.next(), "event: check_result\ndata: {\"monitor_id\":2}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// On shutdown the hub ends every stream.
func TestShutdownEndsStreams(t *testing.T) {
	e := newEnv(t)
	s := e.signedIn("ada@example.com").stream()
	s.next() // connected
	e.stopHub()
	s.ends()
}

// While the hub isn't listening, a stream is refused, so it can't miss
// events unnoticed.
func TestRefusedWhileNotListening(t *testing.T) {
	h := New(nil, discard)
	rec := httptest.NewRecorder()
	h.serve(rec, httptest.NewRequest(http.MethodGet, "/api/events", http.NoBody), nil)
	if rec.Code != http.StatusServiceUnavailable || h.open() != 0 {
		t.Fatalf("status %d with %d streams, want 503 with none", rec.Code, h.open())
	}
}

// A stream that falls more than backlog events behind is ended; the
// others keep going.
func TestSlowStreamEnded(t *testing.T) {
	h := New(nil, discard)
	h.start()
	slow, _ := h.subscribe()
	fast, _ := h.subscribe()
	for range backlog + 1 {
		h.publish(Notification{Channel: "check_result", Payload: "x"})
		<-fast
	}
	for range backlog {
		<-slow
	}
	if _, open := <-slow; open {
		t.Fatal("the slow stream is still open")
	}
	if n := h.open(); n != 1 {
		t.Fatalf("%d streams open, want 1", n)
	}
	h.unsubscribe(slow) // a no-op after the hub closed it
}

func TestFormat(t *testing.T) {
	tests := []struct{ name, data, want string }{
		{"check_result", `{"a":1}`, "event: check_result\ndata: {\"a\":1}\n\n"},
		{"monitor_state", "one\ntwo", "event: monitor_state\ndata: one\ndata: two\n\n"},
		{"agent_state", "", "event: agent_state\ndata: \n\n"},
	}
	for _, tt := range tests {
		if got := string(format(tt.name, tt.data)); got != tt.want {
			t.Errorf("format(%q, %q) = %q, want %q", tt.name, tt.data, got, tt.want)
		}
	}
}

// A subscription gets every notification, the extra channels included,
// while the session streams get only theirs.
func TestSubscription(t *testing.T) {
	h := New(nil, discard)
	h.AlsoListen("display_changed", "check_result")
	if got := h.listened(); !slices.Equal(got, append(slices.Clone(channels), "display_changed")) {
		t.Fatalf("listened = %v", got)
	}
	if _, ok := h.Subscribe(); ok {
		t.Fatal("subscribed while not listening")
	}
	h.start()
	stream, _ := h.subscribe()
	sub, ok := h.Subscribe()
	if !ok {
		t.Fatal("can't subscribe while listening")
	}
	h.publish(Notification{Channel: "display_changed", Payload: `{"display_id":1}`})
	h.publish(Notification{Channel: "monitor_state", Payload: "{}"})
	if n := <-sub.C; n.Channel != "display_changed" || n.Payload != `{"display_id":1}` {
		t.Fatalf("first notification = %+v", n)
	}
	if n := <-sub.C; n.Channel != "monitor_state" {
		t.Fatalf("second notification = %+v", n)
	}
	if msg := string(<-stream); !strings.HasPrefix(msg, "event: monitor_state\n") {
		t.Fatalf("the stream got %q first, want only monitor_state", msg)
	}
	h.stop()
	if _, open := <-sub.C; open {
		t.Fatal("the subscription is still open after the listener stopped")
	}
	sub.Close() // a no-op after the hub closed it
	if n := h.open(); n != 0 {
		t.Fatalf("%d open, want 0", n)
	}
}
