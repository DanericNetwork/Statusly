package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
)

// testPublicURL is the site's address in the tests, the base of links.
const testPublicURL = "https://status.example.com/"

// env is the notification routes and the auth routes on a fresh database,
// with the real webhook and Discord types, a rate-limited type, a "gated"
// type that is available only when the test says so, a browser and a
// clock the test moves.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	s      *Service
	gated  *gatedType
	srv    *httptest.Server
	client *http.Client
	csrf   string
	now    time.Time
	// rateLimit is the wait every send of type rateLimitedType asks for.
	rateLimit time.Duration
}

// rateLimitedType names a channel type whose every send is rate limited.
const rateLimitedType = "rate_limited"

type rateLimited struct{ wait *time.Duration }

func (rateLimited) Validate(json.RawMessage) error { return nil }

func (r rateLimited) Send(context.Context, json.RawMessage, notify.Message) error {
	return &notify.RetryAfterError{After: *r.wait, Err: errors.New("status 429")}
}

// gatedType is a channel type that needs something set up first, as email
// needs the SMTP settings. Its config is any object.
type gatedType struct{ available atomic.Bool }

func (g *gatedType) Validate(json.RawMessage) error { return nil }

func (g *gatedType) Send(context.Context, json.RawMessage, notify.Message) error { return nil }

func (g *gatedType) Available() error {
	if !g.available.Load() {
		return errors.New("the gate is not set up")
	}
	return nil
}

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t), gated: &gatedType{}, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New("test"))
	notifiers.Register("gated", e.gated)
	notifiers.Register(discord.Type, discord.New("test"))
	notifiers.Register(rateLimitedType, rateLimited{&e.rateLimit})
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	e.s = New(e.pool, notifiers, box, Config{
		SiteName:  func() string { return "Acme Status" },
		Language:  func() string { return "en" },
		PublicURL: func() string { return testPublicURL },
		Logger:    discard,
	})
	e.s.now = func() time.Time { return e.now }

	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), e.s.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{Jar: jar}
	return e
}

// signIn signs up a member in e's browser and keeps its CSRF token.
func (e *env) signIn() {
	e.t.Helper()
	got := e.do(http.MethodGet, "/api/auth/csrf", nil)
	want(e.t, got, http.StatusOK)
	e.csrf = got.body["csrf_token"].(string)
	got = e.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": "ada@example.com", "password": "correct horse battery"})
	want(e.t, got, http.StatusCreated)
	e.csrf = got.body["csrf_token"].(string)
}

type answer struct {
	status int
	body   map[string]any
}

// do sends a request with e's cookies and CSRF token. A string body is sent
// as is, anything else as JSON.
func (e *env) do(method, path string, body any) answer {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if e.csrf != "" {
		req.Header.Set(auth.CSRFHeader, e.csrf)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %v", a.status, status, a.body)
	}
}

// decode turns an answer's value into v.
func decode(t *testing.T, value any, v any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func channelOf(t *testing.T, a answer) Channel {
	t.Helper()
	var c Channel
	decode(t, a.body["channel"], &c)
	return c
}

// fields returns the field errors of an answer.
func fields(a answer) map[string]any {
	f, _ := a.body["fields"].(map[string]any)
	return f
}

func (e *env) create(body map[string]any) Channel {
	e.t.Helper()
	got := e.do(http.MethodPost, "/api/notifications/channels", body)
	want(e.t, got, http.StatusCreated)
	return channelOf(e.t, got)
}

func channelPath(id int64, suffix string) string {
	return fmt.Sprintf("/api/notifications/channels/%d%s", id, suffix)
}

// webhookChannel is a create body for a webhook to url.
func webhookChannel(name, url string) map[string]any {
	return map[string]any{"name": name, "type": "webhook", "config": map[string]any{"url": url}}
}

// configOf decodes a channel's webhook config.
func configOf(t *testing.T, c Channel) webhook.Config {
	t.Helper()
	var cfg webhook.Config
	if err := json.Unmarshal(c.Config, &cfg); err != nil {
		t.Fatalf("config %s: %v", c.Config, err)
	}
	return cfg
}

// hook is a webhook receiver. answer gives the status of the nth request,
// counting from 1; nil answers 204.
type hook struct {
	srv    *httptest.Server
	answer func(n int) int

	mu   sync.Mutex
	reqs []hookRequest
}

type hookRequest struct {
	body      []byte
	signature string
	payload   map[string]any
}

func newHook(t *testing.T, answer func(n int) int) *hook {
	t.Helper()
	h := &hook{answer: answer}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := hookRequest{body: body, signature: r.Header.Get(webhook.SignatureHeader)}
		_ = json.Unmarshal(body, &req.payload)
		h.mu.Lock()
		h.reqs = append(h.reqs, req)
		n := len(h.reqs)
		h.mu.Unlock()
		status := http.StatusNoContent
		if h.answer != nil {
			status = h.answer(n)
		}
		w.WriteHeader(status)
		if status >= 300 {
			fmt.Fprintf(w, "failure %d", n)
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hook) requests() []hookRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hookRequest(nil), h.reqs...)
}

func failing(int) int { return http.StatusInternalServerError }

func TestChannelCRUD(t *testing.T) {
	e := newEnv(t)
	e.signIn()

	created := e.create(webhookChannel("Ops", "https://hooks.example.com/ops"))
	if created.ID == 0 || created.Name != "Ops" || created.Type != "webhook" {
		t.Fatalf("created %+v", created)
	}
	if !created.Enabled || created.IsDefault {
		t.Errorf("enabled %v, is_default %v; want true, false", created.Enabled, created.IsDefault)
	}
	if !created.CreatedAt.Equal(e.now) || !created.UpdatedAt.Equal(e.now) {
		t.Errorf("created_at %v, updated_at %v; want %v", created.CreatedAt, created.UpdatedAt, e.now)
	}
	if cfg := configOf(t, created); cfg.URL != "https://hooks.example.com/ops" || cfg.Secret != "" {
		t.Errorf("config %s", created.Config)
	}
	other := e.create(map[string]any{
		"name": "alerts", "type": "webhook", "config": map[string]any{"url": "https://hooks.example.com/a"},
		"is_default": true, "enabled": false,
	})
	if other.Enabled || !other.IsDefault {
		t.Errorf("enabled %v, is_default %v; want false, true", other.Enabled, other.IsDefault)
	}

	got := e.do(http.MethodGet, "/api/notifications/channels", nil)
	want(t, got, http.StatusOK)
	var list []Channel
	decode(t, got.body["channels"], &list)
	if len(list) != 2 || list[0].ID != other.ID || list[1].ID != created.ID {
		t.Fatalf("list %+v, want alerts then Ops", list)
	}

	// A PATCH changes only what it sends.
	e.now = e.now.Add(time.Minute)
	got = e.do(http.MethodPatch, channelPath(created.ID, ""), map[string]any{"name": "  Operations  "})
	want(t, got, http.StatusOK)
	renamed := channelOf(t, got)
	if renamed.Name != "Operations" || !renamed.Enabled || renamed.IsDefault ||
		configOf(t, renamed).URL != "https://hooks.example.com/ops" || !renamed.CreatedAt.Equal(created.CreatedAt) ||
		!renamed.UpdatedAt.Equal(e.now) {
		t.Errorf("after renaming %+v", renamed)
	}
	got = e.do(http.MethodPatch, channelPath(created.ID, ""), map[string]any{"enabled": false, "is_default": true})
	want(t, got, http.StatusOK)
	if c := channelOf(t, got); c.Enabled || !c.IsDefault || c.Name != "Operations" {
		t.Errorf("after turning off %+v", c)
	}
	got = e.do(http.MethodPatch, channelPath(created.ID, ""), map[string]any{"config": map[string]any{"url": "https://hooks.example.com/new"}})
	want(t, got, http.StatusOK)
	if cfg := configOf(t, channelOf(t, got)); cfg.URL != "https://hooks.example.com/new" {
		t.Errorf("after a new config %+v", cfg)
	}

	want(t, e.do(http.MethodDelete, channelPath(created.ID, ""), nil), http.StatusNoContent)
	want(t, e.do(http.MethodDelete, channelPath(created.ID, ""), nil), http.StatusNotFound)
	want(t, e.do(http.MethodPatch, channelPath(created.ID, ""), map[string]any{"name": "x"}), http.StatusNotFound)
	got = e.do(http.MethodGet, "/api/notifications/channels", nil)
	decode(t, got.body["channels"], &list)
	if len(list) != 1 || list[0].ID != other.ID {
		t.Errorf("after deleting, list %+v", list)
	}
}

func TestChannelInvalid(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	tests := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"empty name", map[string]any{"name": "  ", "type": "webhook", "config": map[string]any{"url": "https://example.com"}}, "name"},
		{"long name", map[string]any{"name": strings.Repeat("x", MaxNameLength+1), "type": "webhook", "config": map[string]any{"url": "https://example.com"}}, "name"},
		{"no type", map[string]any{"name": "Ops", "config": map[string]any{"url": "https://example.com"}}, "type"},
		{"unknown type", map[string]any{"name": "Ops", "type": "pigeon", "config": map[string]any{}}, "type"},
		{"config not an object", map[string]any{"name": "Ops", "type": "webhook", "config": "https://example.com"}, "config"},
		{"no url", map[string]any{"name": "Ops", "type": "webhook"}, "config.url"},
		{"bad url", map[string]any{"name": "Ops", "type": "webhook", "config": map[string]any{"url": "ftp://example.com"}}, "config.url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPost, "/api/notifications/channels", tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if fields(got)[tt.field] == nil {
				t.Errorf("fields %v, want %q", fields(got), tt.field)
			}
		})
	}

	c := e.create(webhookChannel("Ops", "https://example.com"))
	got := e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"config": map[string]any{"url": "not a url"}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["config.url"] == nil {
		t.Errorf("fields %v, want config.url", fields(got))
	}
	got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"name": ""})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["name"] == nil {
		t.Errorf("fields %v, want name", fields(got))
	}
	want(t, e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{}), http.StatusBadRequest)
	want(t, e.do(http.MethodPatch, channelPath(c.ID, ""), "{not json"), http.StatusBadRequest)
	want(t, e.do(http.MethodPost, "/api/notifications/channels", "{not json"), http.StatusBadRequest)
	if got := e.do(http.MethodGet, "/api/notifications/channels", nil); len(got.body["channels"].([]any)) != 1 {
		t.Errorf("channels %v, want only the valid one", got.body["channels"])
	}
}

// A type that needs something set up first, as email needs the SMTP
// settings, can't be picked for a new channel until it is. A channel made
// before then keeps working as a channel.
func TestUnavailableType(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	types := func() map[string]bool {
		t.Helper()
		got := e.do(http.MethodGet, "/api/notifications/types", nil)
		want(t, got, http.StatusOK)
		var list []typeInfo
		decode(t, got.body["types"], &list)
		out := map[string]bool{}
		for _, ti := range list {
			out[ti.Type] = ti.Available
		}
		return out
	}
	wantTypes := map[string]bool{"webhook": true, "discord": true, rateLimitedType: true, "gated": false}
	if got := types(); !maps.Equal(got, wantTypes) {
		t.Fatalf("types %v, want %v", got, wantTypes)
	}

	gated := map[string]any{"name": "Gate", "type": "gated", "config": map[string]any{}}
	got := e.do(http.MethodPost, "/api/notifications/channels", gated)
	want(t, got, http.StatusUnprocessableEntity)
	if msg := fields(got)["type"]; msg != "The gate is not set up." {
		t.Errorf("fields %v, want the reason under type", fields(got))
	}
	hook := e.create(webhookChannel("Ops", "https://example.com"))
	got = e.do(http.MethodPatch, channelPath(hook.ID, ""), map[string]any{"type": "gated", "config": map[string]any{}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["type"] == nil {
		t.Errorf("changing to an unavailable type: fields %v", fields(got))
	}

	e.gated.available.Store(true)
	if got := types(); !got["gated"] {
		t.Fatalf("types %v once set up", got)
	}
	c := e.create(gated)

	// Taken away again: the channel stays, and can still be changed.
	e.gated.available.Store(false)
	got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"name": "Gate 2", "enabled": false})
	want(t, got, http.StatusOK)
	if ch := channelOf(t, got); ch.Name != "Gate 2" || ch.Enabled {
		t.Errorf("after the edit %+v", ch)
	}
}

func TestChannelsNeedSignIn(t *testing.T) {
	e := newEnv(t)
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/notifications/types"},
		{http.MethodGet, "/api/notifications/channels"},
		{http.MethodPost, "/api/notifications/channels"},
		{http.MethodPatch, "/api/notifications/channels/1"},
		{http.MethodDelete, "/api/notifications/channels/1"},
		{http.MethodPost, "/api/notifications/channels/1/test"},
		{http.MethodPost, "/api/notifications/test"},
	} {
		want(t, e.do(r.method, r.path, webhookChannel("Ops", "https://example.com")), http.StatusUnauthorized)
	}
}

// sign is the HMAC a receiver computes for a body.
func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestChannelSecret(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	const secret = "whsec_0123456789abcdef"
	h := newHook(t, nil)

	body := webhookChannel("Ops", h.srv.URL)
	body["config"].(map[string]any)["secret"] = secret
	c := e.create(body)
	mask := configOf(t, c).Secret
	if !strings.Contains(mask, "…") || strings.Contains(mask, secret) {
		t.Fatalf("secret in the answer %q, want a mask", mask)
	}
	got := e.do(http.MethodGet, "/api/notifications/channels", nil)
	var list []Channel
	decode(t, got.body["channels"], &list)
	if s := configOf(t, list[0]).Secret; s != mask {
		t.Errorf("secret in the list %q, want %q", s, mask)
	}

	var stored string
	if err := e.pool.QueryRow(t.Context(), `SELECT config->>'secret' FROM notification_channels WHERE id = $1`, c.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "" || strings.Contains(stored, secret) || stored == mask {
		t.Errorf("stored secret %q, want ciphertext", stored)
	}

	// A PATCH without a config keeps the secret.
	got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"name": "Operations"})
	want(t, got, http.StatusOK)
	if s := configOf(t, channelOf(t, got)).Secret; s != mask {
		t.Errorf("secret after renaming %q, want %q", s, mask)
	}
	got = e.do(http.MethodPost, channelPath(c.ID, "/test"), nil)
	want(t, got, http.StatusOK)
	if got.body["ok"] != true {
		t.Fatalf("test %v", got.body)
	}
	reqs := h.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	if reqs[0].signature != sign(secret, reqs[0].body) {
		t.Errorf("signature %q doesn't match the secret", reqs[0].signature)
	}

	// A mask sent back is refused, on a save and on a test.
	got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"config": map[string]any{"url": h.srv.URL, "secret": mask}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["config.secret"] == nil {
		t.Errorf("fields %v, want config.secret", fields(got))
	}
	got = e.do(http.MethodPost, "/api/notifications/test", map[string]any{"type": "webhook", "config": map[string]any{"url": h.srv.URL, "secret": mask}})
	want(t, got, http.StatusOK)
	if got.body["ok"] != false || got.body["error"] == "" || fields(got)["config.secret"] == nil {
		t.Errorf("test with a mask %v, want ok false with config.secret", got.body)
	}
	if n := len(h.requests()); n != 1 {
		t.Errorf("%d requests, want no more after the refusals", n)
	}

	// Testing an edit: with channel_id, a secret left out is the stored one.
	other := newHook(t, nil)
	got = e.do(http.MethodPost, "/api/notifications/test",
		map[string]any{"type": "webhook", "config": map[string]any{"url": other.srv.URL}, "channel_id": c.ID})
	want(t, got, http.StatusOK)
	if got.body["ok"] != true {
		t.Fatalf("test of an edit %v", got.body)
	}
	if reqs := other.requests(); len(reqs) != 1 || reqs[0].signature != sign(secret, reqs[0].body) {
		t.Errorf("test of an edit sent %+v, want one request signed with the stored secret", reqs)
	}
	want(t, e.do(http.MethodPost, "/api/notifications/test",
		map[string]any{"type": "webhook", "config": map[string]any{"url": other.srv.URL}, "channel_id": c.ID + 100}), http.StatusNotFound)
}

// A Discord channel's URL is a required secret: an edit that leaves it out
// keeps the stored one, and validation sees it.
func TestChannelRequiredSecret(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	const hookURL = "https://discord.com/api/webhooks/1234567890/tok_EN-abcdefgh"
	stored := func(id int64) discord.Config {
		t.Helper()
		var raw json.RawMessage
		if err := e.pool.QueryRow(t.Context(), `SELECT config FROM notification_channels WHERE id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		plain, err := e.s.open(discord.Type, raw)
		if err != nil {
			t.Fatal(err)
		}
		var cfg discord.Config
		if err := json.Unmarshal(plain, &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	got := e.do(http.MethodPost, "/api/notifications/channels", map[string]any{"name": "Discord", "type": "discord", "config": map[string]any{}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["config.url"] == nil {
		t.Errorf("fields %v, want config.url", fields(got))
	}

	c := e.create(map[string]any{"name": "Discord", "type": "discord", "config": map[string]any{"url": hookURL}})
	var shown discord.Config
	if err := json.Unmarshal(c.Config, &shown); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown.URL, "…") || strings.Contains(shown.URL, "tok_EN") {
		t.Errorf("url in the answer %q, want a mask", shown.URL)
	}

	got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"config": map[string]any{"username": "Status bot", "mention": "@here"}})
	want(t, got, http.StatusOK)
	if cfg := stored(c.ID); cfg.URL != hookURL || cfg.Username != "Status bot" || cfg.Mention != discord.Here {
		t.Errorf("stored after an edit without the url %+v", cfg)
	}

	for name, config := range map[string]map[string]any{
		"removed": {"url": ""},
		"masked":  {"url": shown.URL},
	} {
		got = e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"config": config})
		want(t, got, http.StatusUnprocessableEntity)
		if fields(got)["config.url"] == nil {
			t.Errorf("%s: fields %v, want config.url", name, fields(got))
		}
		got = e.do(http.MethodPost, "/api/notifications/test", map[string]any{"type": "discord", "config": config, "channel_id": c.ID})
		if got.body["ok"] != false || fields(got)["config.url"] == nil {
			t.Errorf("%s: test %v, want ok false with config.url", name, got.body)
		}
	}
	if cfg := stored(c.ID); cfg.URL != hookURL {
		t.Errorf("url after the refusals %q", cfg.URL)
	}

	// A webhook turned into a Discord channel keeps no secret of the old
	// type, so it needs a URL.
	h := newHook(t, nil)
	w := e.create(webhookChannel("Ops", h.srv.URL))
	got = e.do(http.MethodPatch, channelPath(w.ID, ""), map[string]any{"type": "discord", "config": map[string]any{}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields(got)["config.url"] == nil {
		t.Errorf("fields %v, want config.url", fields(got))
	}
}

func TestTestUnsaved(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, nil)
	test := func(url string) answer {
		t.Helper()
		got := e.do(http.MethodPost, "/api/notifications/test", map[string]any{"type": "webhook", "config": map[string]any{"url": url}})
		want(t, got, http.StatusOK)
		return got
	}

	got := test("not a url")
	if got.body["ok"] != false || got.body["error"] == "" || fields(got)["config.url"] == nil {
		t.Errorf("malformed URL: %v", got.body)
	}

	got = test("http://127.0.0.1:1/")
	msg, _ := got.body["error"].(string)
	if got.body["ok"] != false || msg == "" || len(msg) > 100 || strings.Contains(msg, "127.0.0.1") {
		t.Errorf("unreachable URL: %v, want ok false with a short error", got.body)
	}

	got = test(h.srv.URL)
	if got.body["ok"] != true || got.body["error"] != nil {
		t.Fatalf("working URL: %v", got.body)
	}
	reqs := h.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	p := reqs[0].payload
	if p["event"] != "test" || p["monitor"] != nil || p["url"] != testPublicURL ||
		!strings.Contains(p["message"].(string), "Acme Status") {
		t.Errorf("payload %v", p)
	}

	got = e.do(http.MethodPost, "/api/notifications/test", map[string]any{"type": "pigeon", "config": map[string]any{}})
	want(t, got, http.StatusOK)
	if got.body["ok"] != false || fields(got)["type"] == nil {
		t.Errorf("unknown type: %v", got.body)
	}
}

func TestTestChannel(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	ok := newHook(t, nil)
	broken := newHook(t, failing)

	// A turned-off channel can still be tested.
	working := e.create(map[string]any{"name": "Ops", "type": "webhook", "config": map[string]any{"url": ok.srv.URL}, "enabled": false})
	got := e.do(http.MethodPost, channelPath(working.ID, "/test"), nil)
	want(t, got, http.StatusOK)
	if got.body["ok"] != true {
		t.Errorf("working channel: %v", got.body)
	}
	if reqs := ok.requests(); len(reqs) != 1 || reqs[0].payload["event"] != "test" || reqs[0].signature != "" {
		t.Errorf("requests %+v, want one unsigned test", reqs)
	}

	failed := e.create(webhookChannel("Broken", broken.srv.URL))
	got = e.do(http.MethodPost, channelPath(failed.ID, "/test"), nil)
	want(t, got, http.StatusOK)
	if msg, _ := got.body["error"].(string); got.body["ok"] != false || !strings.Contains(msg, "status 500") {
		t.Errorf("failing channel: %v, want ok false mentioning status 500", got.body)
	}

	want(t, e.do(http.MethodPost, channelPath(failed.ID+100, "/test"), nil), http.StatusNotFound)
	want(t, e.do(http.MethodPost, "/api/notifications/channels/abc/test", nil), http.StatusNotFound)
}
