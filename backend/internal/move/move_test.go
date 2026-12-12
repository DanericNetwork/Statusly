package move

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRefused(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/api/monitors", true},
		{http.MethodPatch, "/api/monitors/1", true},
		{http.MethodDelete, "/api/incidents/3", true},
		{http.MethodPut, "/api/admin/settings/general", true},
		{http.MethodPost, "/api/push/abc", true},
		{http.MethodPost, "/api/auth/signup", true},
		{http.MethodPost, "/api/auth/password-reset", true},
		// Agents: every call, reads too.
		{http.MethodPost, "/api/agent/v1/results", true},
		{http.MethodGet, "/api/agent/v1/config", true},
		{http.MethodPost, "/api/agent/v1/enroll", true},
		// Reads, public status pages among them.
		{http.MethodGet, "/api/monitors", false},
		{http.MethodGet, "/api/public/status/main", false},
		{http.MethodHead, "/api/monitors", false},
		// Allowed writes.
		{http.MethodPost, "/api/auth/login", false},
		{http.MethodPost, "/api/auth/logout", false},
		{http.MethodPost, "/api/admin/transfer/export", false},
		{http.MethodDelete, "/api/admin/transfer/move", false},
		{http.MethodPost, "/api/setup/finish", false},
		// The new server's report of a direct transfer.
		{http.MethodPost, "/api/transfer/report", false},
		// Not the API: the web app's pages.
		{http.MethodPost, "/monitors", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		if got := refused(r); got != c.want {
			t.Errorf("refused(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func TestStartCancel(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	ctx := t.Context()
	m, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	if m.Moving() {
		t.Fatal("a new instance moves")
	}
	if err := m.Cancel(ctx); !errors.Is(err, ErrNotMoving) {
		t.Errorf("Cancel without a move = %v, want ErrNotMoving", err)
	}

	since, err := m.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Since(); !ok || !got.Equal(since) {
		t.Errorf("Since() = %v, %v; want %v, true", got, ok, since)
	}
	if _, err := m.Start(ctx); !errors.Is(err, ErrAlreadyMoving) {
		t.Errorf("second Start = %v, want ErrAlreadyMoving", err)
	}

	// A restart, or another backend, reads the state from the database.
	other, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	if !other.Moving() {
		t.Error("a second backend doesn't see the move")
	}

	if err := m.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Moving() {
		t.Error("still moving after Cancel")
	}
}

func TestCancelSinceAndMarkMoved(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	ctx := t.Context()
	m, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.MarkMoved(ctx, "https://new.example.com"); !errors.Is(err, ErrNotMoving) {
		t.Errorf("MarkMoved without a move = %v, want ErrNotMoving", err)
	}
	first, err := m.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.MarkMoved(ctx, "https://new.example.com"); err != nil {
		t.Fatal(err)
	}
	if m.MovedTo() != "https://new.example.com" || m.state().MovedTo != "https://new.example.com" {
		t.Errorf("MovedTo = %q", m.MovedTo())
	}
	// Another backend reads it too.
	other, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	if other.MovedTo() != "https://new.example.com" {
		t.Errorf("other backend's MovedTo = %q", other.MovedTo())
	}

	// Cancelling clears it, and a later move is not the first one.
	if err := m.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if m.MovedTo() != "" {
		t.Errorf("MovedTo after Cancel = %q", m.MovedTo())
	}
	time.Sleep(2 * time.Millisecond)
	second, err := m.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CancelSince(ctx, first); !errors.Is(err, ErrNotMoving) {
		t.Errorf("CancelSince(first) = %v, want ErrNotMoving", err)
	}
	if !m.Moving() {
		t.Fatal("CancelSince ended a later move")
	}
	if err := m.CancelSince(ctx, second); err != nil || m.Moving() {
		t.Errorf("CancelSince(second) = %v, moving %v", err, m.Moving())
	}
}

func TestRunFollowsOtherBackends(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	follower, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); follower.Run(ctx) }()
	defer func() { cancel(); <-done }()

	leader, err := Load(ctx, pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	wait := func(want bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for follower.Moving() != want {
			if time.Now().After(deadline) {
				t.Fatalf("follower.Moving() stayed %v", !want)
			}
			// Start may notify before the follower listens; poke again.
			_, _ = pool.Exec(ctx, `SELECT pg_notify($1, '')`, Channel)
			time.Sleep(50 * time.Millisecond)
		}
	}
	if _, err := leader.Start(ctx); err != nil {
		t.Fatal(err)
	}
	wait(true)
	if err := leader.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	wait(false)
}

func TestRoutes(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	a := auth.New(pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	m, err := Load(t.Context(), pool, discard)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), m.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	// A stand-in for a write elsewhere in the API.
	mux.HandleFunc("POST /api/monitors", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusCreated) })
	srv := httptest.NewServer(m.Gate(mux))
	t.Cleanup(srv.Close)

	admin := browser(t, srv, "boss@example.com")
	member := browser(t, srv, "member@example.com")
	if _, err := pool.Exec(t.Context(), `UPDATE users SET role = 'admin' WHERE email = 'boss@example.com'`); err != nil {
		t.Fatal(err)
	}

	if status, _ := member.call(http.MethodPost, "/api/admin/transfer/move"); status != http.StatusForbidden {
		t.Errorf("a member starts a move: status %d, want 403", status)
	}
	if status, _ := member.call(http.MethodPost, "/api/monitors"); status != http.StatusCreated {
		t.Errorf("a write before the move: status %d, want 201", status)
	}

	status, body := admin.call(http.MethodPost, "/api/admin/transfer/move")
	if status != http.StatusOK || body["moving"] != true || body["since"] == nil {
		t.Fatalf("start: status %d, body %v", status, body)
	}
	if status, body := admin.call(http.MethodPost, "/api/admin/transfer/move"); status != http.StatusConflict || body["code"] != "already_moving" {
		t.Errorf("start again: status %d, body %v; want 409 already_moving", status, body)
	}
	status, body = member.call(http.MethodPost, "/api/monitors")
	if status != http.StatusServiceUnavailable || body["code"] != Code {
		t.Errorf("a write during the move: status %d, body %v; want 503 moving", status, body)
	}
	if status, body := member.call(http.MethodGet, "/api/move"); status != http.StatusOK || body["moving"] != true {
		t.Errorf("GET /api/move: status %d, body %v", status, body)
	}

	if status, _ := member.call(http.MethodDelete, "/api/admin/transfer/move"); status != http.StatusForbidden {
		t.Errorf("a member cancels the move: status %d, want 403", status)
	}
	if status, body := admin.call(http.MethodDelete, "/api/admin/transfer/move"); status != http.StatusOK || body["moving"] != false {
		t.Errorf("cancel: status %d, body %v", status, body)
	}
	if status, _ := member.call(http.MethodPost, "/api/monitors"); status != http.StatusCreated {
		t.Errorf("a write after cancelling: status %d, want 201", status)
	}
	if status, body := admin.call(http.MethodDelete, "/api/admin/transfer/move"); status != http.StatusConflict || body["code"] != "not_moving" {
		t.Errorf("cancel again: status %d, body %v; want 409 not_moving", status, body)
	}
}

type client struct {
	t    *testing.T
	srv  *httptest.Server
	http *http.Client
	csrf string
}

// browser signs up an account, a member, in a new browser.
func browser(t *testing.T, srv *httptest.Server, email string) *client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, srv: srv, http: &http.Client{Jar: jar}}
	_, res := c.send(http.MethodGet, "/api/auth/csrf", "")
	c.csrf, _ = res["csrf_token"].(string)
	_, res = c.send(http.MethodPost, "/api/auth/signup", `{"email":"`+email+`","password":"correct horse battery"}`)
	tok, ok := res["csrf_token"].(string)
	if !ok {
		t.Fatalf("sign up %s: %v", email, res)
	}
	c.csrf = tok
	return c
}

func (c *client) call(method, path string) (int, map[string]any) {
	return c.send(method, path, "")
}

func (c *client) send(method, path, body string) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequestWithContext(c.t.Context(), method, c.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set(auth.CSRFHeader, c.csrf)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}
