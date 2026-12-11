package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/server"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

const adminPassword = "correct horse battery"

// syncBuffer is a log sink the server's goroutines can share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// env is the API on a fresh database, served the way serve does it, with a
// clock the test moves.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	box    *crypt.Box
	vars   map[string]string
	cfg    *settings.Store
	a      *auth.Auth
	s      *Setup
	srv    *httptest.Server
	client *http.Client
	logs   *syncBuffer
	now    time.Time
	token  string
}

type option func(*env, *Config)

func withEnv(k, v string) option { return func(e *env, _ *Config) { e.vars[k] = v } }

func withConfig(f func(*Config)) option { return func(_ *env, c *Config) { f(c) } }

func newEnv(t *testing.T, opts ...option) *env {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, pool: dbtest.EmptyDB(t), box: box, vars: map[string]string{}, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	cfg := Config{Version: "test", Ready: e.pool.Ping}
	for _, o := range opts {
		o(e, &cfg)
	}
	e.open(cfg)
	return e
}

func (e *env) getenv(k string) string { return e.vars[k] }

// open starts a backend on e's database, as serve does.
func (e *env) open(cfg Config) {
	e.t.Helper()
	ctx := e.t.Context()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	var err error
	e.cfg, err = settings.Open(ctx, e.pool, e.box, e.getenv, discard)
	if err != nil {
		e.t.Fatal(err)
	}
	e.a = auth.New(e.pool, auth.Config{
		Logger:     discard,
		SignupOpen: func() bool { return settings.Get(e.cfg, settings.SignupOpen) },
		SiteName:   func() string { return settings.Get(e.cfg, settings.SiteName) },
	})
	e.logs = &syncBuffer{}
	cfg.Settings, cfg.Auth = e.cfg, e.a
	cfg.Logger = slog.New(slog.NewJSONHandler(e.logs, nil))
	e.s, err = Open(ctx, e.pool, e.box, e.getenv, cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.s.now = func() time.Time { return e.now }
	e.token = loggedToken(e.logs.String())

	srv := server.New(server.Config{Version: "test", Logger: discard, Gate: e.s.Gate}, merge(e.a.Routes(), e.s.Routes(), e.s.AdminRoutes()))
	if e.srv != nil {
		e.srv.Close()
	}
	e.srv = httptest.NewServer(srv.Handler())
	e.t.Cleanup(e.srv.Close)
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func merge(areas ...map[string]http.Handler) map[string]http.Handler {
	all := map[string]http.Handler{}
	for _, a := range areas {
		for k, v := range a {
			all[k] = v
		}
	}
	return all
}

// loggedToken finds the setup_token in JSON log lines, or "".
func loggedToken(logs string) string {
	sc := bufio.NewScanner(strings.NewReader(logs))
	for sc.Scan() {
		var line map[string]any
		if json.Unmarshal(sc.Bytes(), &line) == nil {
			if tok, ok := line["setup_token"].(string); ok {
				return tok
			}
		}
	}
	return ""
}

type answer struct {
	status int
	header http.Header
	body   map[string]any
}

// do sends a request; token "" sends no X-Setup-Token.
func (e *env) do(method, path, token string, body any, header ...string) answer {
	e.t.Helper()
	return e.doWith(e.client, method, path, token, body, header...)
}

// doWith is do from another browser, with its own cookies.
func (e *env) doWith(c *http.Client, method, path, token string, body any, header ...string) answer {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode, header: res.Header}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func (e *env) wizard(method, path string, body any) answer {
	e.t.Helper()
	return e.do(method, path, e.token, body)
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %v", a.status, status, a.body)
	}
}

// overview reads GET /api/setup into its type.
func (e *env) overview() overview {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(e.t.Context(), http.MethodGet, e.srv.URL+"/api/setup", nil)
	req.Header.Set(TokenHeader, e.token)
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		e.t.Fatalf("GET /api/setup: status %d", res.StatusCode)
	}
	var ov overview
	if err := json.NewDecoder(res.Body).Decode(&ov); err != nil {
		e.t.Fatal(err)
	}
	return ov
}

func stepOf(t *testing.T, ov overview, name string) stepView {
	t.Helper()
	for _, s := range ov.Steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no step %q", name)
	return stepView{}
}

func (e *env) makeAdmin() {
	e.t.Helper()
	want(e.t, e.wizard(http.MethodPut, "/api/setup/steps/admin", adminForm{
		Email: "admin@example.com", Password: adminPassword, PasswordConfirm: adminPassword,
	}), http.StatusCreated)
}

func (e *env) fillSite() {
	e.t.Helper()
	want(e.t, e.wizard(http.MethodPut, "/api/setup/steps/site", map[string]any{
		"settings": map[string]any{"public_url": "https://status.example.com"},
	}), http.StatusOK)
}

func TestFreshInstallIsGated(t *testing.T) {
	e := newEnv(t)

	a := e.do(http.MethodPost, "/api/auth/login", "", map[string]string{"email": "x@example.com", "password": "x"})
	want(t, a, http.StatusServiceUnavailable)
	if a.body["error"] != "setup is not finished" || a.body["setup_url"] != "/setup" {
		t.Errorf("body %v", a.body)
	}

	a = e.do(http.MethodGet, "/api/setup/status", "", nil)
	want(t, a, http.StatusOK)
	if a.body["completed"] != false || a.body["token_from_env"] != false {
		t.Errorf("status %v", a.body)
	}

	a = e.do(http.MethodGet, "/api/anything", "", nil, "Accept", "text/html,application/xhtml+xml")
	want(t, a, http.StatusFound)
	if loc := a.header.Get("Location"); loc != "/setup" {
		t.Errorf("Location %q, want /setup", loc)
	}

	// The allow-list stays open.
	want(t, e.do(http.MethodGet, "/healthz", "", nil), http.StatusOK)
	want(t, e.do(http.MethodGet, "/api/auth/csrf", "", nil), http.StatusOK)
	want(t, e.do(http.MethodGet, "/api/auth/me", "", nil), http.StatusUnauthorized)
	want(t, e.do(http.MethodGet, "/api/auth/options", "", nil), http.StatusServiceUnavailable)
	want(t, e.do(http.MethodGet, "/api/setupx", "", nil), http.StatusServiceUnavailable)
}

func TestTokenIsLoggedUntilSetupIsDone(t *testing.T) {
	e := newEnv(t)
	if len(e.token) != 32 {
		t.Fatalf("logged token %q", e.token)
	}
	first := e.token
	e.open(Config{Ready: e.pool.Ping})
	if e.token != first {
		t.Errorf("second start logged %q, want the stored %q", e.token, first)
	}
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusOK)
}

func TestTokenFromEnv(t *testing.T) {
	const envToken = "a-token-from-dot-env"
	e := newEnv(t, withEnv(TokenEnv, envToken))
	if e.token != "" || strings.Contains(e.logs.String(), envToken) {
		t.Fatalf("SETUP_TOKEN was logged: %s", e.logs.String())
	}
	a := e.do(http.MethodGet, "/api/setup/status", "", nil)
	if a.body["token_from_env"] != true {
		t.Errorf("status %v", a.body)
	}
	// The stored token doesn't work while SETUP_TOKEN overrides it.
	st, err := e.s.q.GetSetupState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stored, err := e.s.storedToken(st)
	if err != nil {
		t.Fatal(err)
	}
	want(t, e.do(http.MethodGet, "/api/setup", stored, nil), http.StatusUnauthorized)
	want(t, e.do(http.MethodGet, "/api/setup", envToken, nil), http.StatusOK)

	_, err = Open(t.Context(), e.pool, e.box, func(string) string { return "short" }, Config{})
	if err == nil {
		t.Error("a short SETUP_TOKEN was accepted")
	}
}

func TestWrongTokensLockTheWizard(t *testing.T) {
	e := newEnv(t)

	a := e.do(http.MethodGet, "/api/setup", "", nil)
	want(t, a, http.StatusUnauthorized)
	if a.body["code"] != "setup_token_required" {
		t.Errorf("no token: %v", a.body)
	}
	for i := range tokenLimit {
		a := e.do(http.MethodGet, "/api/setup", "wrong", nil)
		want(t, a, http.StatusUnauthorized)
		if a.body["code"] != "setup_token_invalid" {
			t.Fatalf("try %d: %v", i+1, a.body)
		}
	}
	// The eleventh wrong token, and then the right one, get 429.
	want(t, e.do(http.MethodGet, "/api/setup", "wrong", nil), http.StatusTooManyRequests)
	a = e.wizard(http.MethodGet, "/api/setup", nil)
	want(t, a, http.StatusTooManyRequests)
	if a.header.Get("Retry-After") != "900" {
		t.Errorf("Retry-After %q", a.header.Get("Retry-After"))
	}

	e.now = e.now.Add(tokenLockout)
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusOK)
}

func TestWrongTokensAgeOut(t *testing.T) {
	e := newEnv(t)
	for range tokenLimit - 1 {
		want(t, e.do(http.MethodGet, "/api/setup", "wrong", nil), http.StatusUnauthorized)
	}
	e.now = e.now.Add(tokenWindow)
	for range tokenLimit - 1 {
		want(t, e.do(http.MethodGet, "/api/setup", "wrong", nil), http.StatusUnauthorized)
	}
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusOK)

	// A right token clears the count.
	for range tokenLimit - 1 {
		want(t, e.do(http.MethodGet, "/api/setup", "wrong", nil), http.StatusUnauthorized)
	}
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusOK)
	for range tokenLimit - 1 {
		want(t, e.do(http.MethodGet, "/api/setup", "wrong", nil), http.StatusUnauthorized)
	}
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusOK)
}

func TestTokenStep(t *testing.T) {
	e := newEnv(t, withConfig(func(c *Config) {
		c.UpToDate = func(context.Context) (bool, error) { return true, nil }
	}))
	ov := e.overview()
	var names []string
	for _, s := range ov.Steps {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "token,admin,site,review" {
		t.Errorf("steps %s", got)
	}
	tok := stepOf(t, ov, StepToken)
	if tok.Status != StatusGreen || tok.Checks == nil || *tok.Checks != (checks{Version: "test", Database: true, Migrations: true}) {
		t.Errorf("token step %+v %+v", tok, tok.Checks)
	}
	if ov.CurrentStep != StepAdmin {
		t.Errorf("current step %s, want admin", ov.CurrentStep)
	}
	want(t, e.wizard(http.MethodPut, "/api/setup/steps/token", map[string]any{}), http.StatusBadRequest)
	want(t, e.wizard(http.MethodPut, "/api/setup/steps/nope", map[string]any{}), http.StatusNotFound)

	// A database that can't be reached, or pending migrations, turn it red.
	e.s.cfg.Ready = func(context.Context) error { return errors.New("down") }
	if tok := stepOf(t, e.overview(), StepToken); tok.Status != StatusRed || tok.Checks.Database || tok.Checks.Migrations {
		t.Errorf("database down: %+v %+v", tok, tok.Checks)
	}
	e.s.cfg.Ready = nil
	e.s.cfg.UpToDate = func(context.Context) (bool, error) { return false, nil }
	if tok := stepOf(t, e.overview(), StepToken); tok.Status != StatusRed || tok.Checks.Migrations {
		t.Errorf("migrations pending: %+v %+v", tok, tok.Checks)
	}
}

func TestAdminStep(t *testing.T) {
	e := newEnv(t)
	put := func(f adminForm) answer { return e.wizard(http.MethodPut, "/api/setup/steps/admin", f) }

	a := put(adminForm{Email: "admin@example.com", Password: adminPassword, PasswordConfirm: "something else"})
	want(t, a, http.StatusUnprocessableEntity)
	if fields, _ := a.body["fields"].(map[string]any); fields["password_confirm"] == nil {
		t.Errorf("mismatch: %v", a.body)
	}
	a = put(adminForm{Email: "not an email", Password: "short", PasswordConfirm: "short"})
	want(t, a, http.StatusUnprocessableEntity)
	if fields, _ := a.body["fields"].(map[string]any); fields["email"] == nil || fields["password"] == nil {
		t.Errorf("invalid: %v", a.body)
	}
	if stepOf(t, e.overview(), StepAdmin).Status != StatusRed {
		t.Error("admin step is not red before an admin exists")
	}

	a = put(adminForm{Email: " Admin@Example.com ", Password: adminPassword, PasswordConfirm: adminPassword})
	want(t, a, http.StatusCreated)
	user, _ := a.body["user"].(map[string]any)
	if user["email"] != "admin@example.com" || user["role"] != auth.RoleAdmin || a.body["csrf_token"] == "" {
		t.Errorf("answer %v", a.body)
	}
	// Signed in at once.
	me := e.do(http.MethodGet, "/api/auth/me", "", nil)
	want(t, me, http.StatusOK)

	a = put(adminForm{Email: "second@example.com", Password: adminPassword, PasswordConfirm: adminPassword})
	want(t, a, http.StatusConflict)
	if a.body["code"] != "admin_exists" {
		t.Errorf("second admin: %v", a.body)
	}
	ov := e.overview()
	if stepOf(t, ov, StepAdmin).Status != StatusGreen || ov.CurrentStep != StepSite {
		t.Errorf("after admin: %+v", ov)
	}
}

func TestAdminStepRace(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	statuses := make([]int, 4)
	for i := range statuses {
		wg.Go(func() {
			body, _ := json.Marshal(adminForm{Email: "admin" + string(rune('a'+i)) + "@example.com", Password: adminPassword, PasswordConfirm: adminPassword})
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, e.srv.URL+"/api/setup/steps/admin", bytes.NewReader(body))
			req.Header.Set(TokenHeader, e.token)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			_ = res.Body.Close()
			statuses[i] = res.StatusCode
		})
	}
	wg.Wait()
	created := 0
	for _, s := range statuses {
		if s == http.StatusCreated {
			created++
		}
	}
	if created != 1 {
		t.Errorf("statuses %v: want exactly one 201", statuses)
	}
}

func TestSiteStep(t *testing.T) {
	e := newEnv(t, withEnv("SITE_NAME", "From env"))
	site := stepOf(t, e.overview(), StepSite)
	if site.Status != StatusRed {
		t.Errorf("site step without a public URL is %s", site.Status)
	}
	for _, info := range site.Settings {
		if info.Key == "site_name" && (!info.Locked || info.Source != settings.SourceEnv) {
			t.Errorf("site_name from env is not flagged: %+v", info)
		}
	}

	// Valid values are saved even when others are not.
	a := e.wizard(http.MethodPut, "/api/setup/steps/site", map[string]any{"settings": map[string]any{
		"public_url": "https://status.example.com",
		"time_zone":  "Mars/Olympus_Mons",
		"site_name":  "Mine",
		"log_level":  "debug",
		"noindex":    true,
	}})
	want(t, a, http.StatusUnprocessableEntity)
	fields, _ := a.body["fields"].(map[string]any)
	if len(fields) != 3 || fields["time_zone"] == nil || fields["site_name"] == nil || fields["log_level"] == nil {
		t.Errorf("fields %v", fields)
	}
	if got := settings.Get(e.cfg, settings.PublicURL); got != "https://status.example.com" {
		t.Errorf("public_url %q", got)
	}
	if !settings.Get(e.cfg, settings.NoIndex) {
		t.Error("noindex was not saved")
	}

	// null resets to the default.
	a = e.wizard(http.MethodPut, "/api/setup/steps/site", map[string]any{"settings": map[string]any{"noindex": nil}})
	want(t, a, http.StatusOK)
	if a.body["status"] != string(StatusGreen) {
		t.Errorf("site step after a public URL: %v", a.body)
	}
	if settings.Get(e.cfg, settings.NoIndex) {
		t.Error("noindex was not reset")
	}
	want(t, e.wizard(http.MethodPost, "/api/setup/steps/site/skip", nil), http.StatusConflict)
}

func TestOptionalSteps(t *testing.T) {
	var pingErr error
	var testedFor string
	e := newEnv(t, withConfig(func(c *Config) {
		c.Integrations = []Step{{
			Name:     "chat",
			Settings: []string{settings.LogLevel.Name()},
			Tests:    []string{"chat"},
			Done:     func(cfg *settings.Store) bool { return settings.Get(cfg, settings.LogLevel) == "debug" },
		}}
		c.Tests = map[string]Test{"chat": func(_ context.Context, admin auth.User) error {
			testedFor = admin.Email
			return pingErr
		}}
	}))
	// A test runs for an admin, so not before there is one.
	a := e.wizard(http.MethodPost, "/api/setup/test/chat", nil)
	want(t, a, http.StatusConflict)
	if a.body["code"] != "admin_required" {
		t.Errorf("test before the admin: %v", a.body)
	}
	e.makeAdmin()
	e.fillSite()

	ov := e.overview()
	chat := stepOf(t, ov, "chat")
	if !chat.Optional || chat.Status != StatusAmber || ov.CurrentStep != "chat" {
		t.Errorf("chat step %+v, current %s", chat, ov.CurrentStep)
	}

	a = e.wizard(http.MethodPost, "/api/setup/steps/chat/skip", nil)
	want(t, a, http.StatusOK)
	if a.body["skipped"] != true {
		t.Errorf("skip: %v", a.body)
	}
	if ov := e.overview(); ov.CurrentStep != StepReview || stepOf(t, ov, StepReview).Status != StatusAmber {
		t.Errorf("after skip: %+v", ov)
	}

	// Saving the step takes the skip back.
	a = e.wizard(http.MethodPut, "/api/setup/steps/chat", map[string]any{"settings": map[string]any{"log_level": "debug"}})
	want(t, a, http.StatusOK)
	if a.body["skipped"] != false || a.body["status"] != string(StatusGreen) {
		t.Errorf("after save: %v", a.body)
	}

	a = e.wizard(http.MethodPost, "/api/setup/test/chat", nil)
	want(t, a, http.StatusOK)
	if a.body["ok"] != true || testedFor != "admin@example.com" {
		t.Errorf("test: %v for %q", a.body, testedFor)
	}
	// From a browser that isn't signed in, the test runs for the first admin.
	testedFor = ""
	jar, _ := cookiejar.New(nil)
	a = e.doWith(&http.Client{Jar: jar}, http.MethodPost, "/api/setup/test/chat", e.token, nil)
	if a.body["ok"] != true || testedFor != "admin@example.com" {
		t.Errorf("test from another browser: %v for %q", a.body, testedFor)
	}
	pingErr = errors.New("connection refused")
	a = e.wizard(http.MethodPost, "/api/setup/test/chat", nil)
	if a.body["ok"] != false || a.body["error"] != "connection refused" {
		t.Errorf("failing test: %v", a.body)
	}
	pingErr = ErrCannotTest
	want(t, e.wizard(http.MethodPost, "/api/setup/test/chat", nil), http.StatusConflict)
	want(t, e.wizard(http.MethodPost, "/api/setup/test/nope", nil), http.StatusNotFound)
	want(t, e.do(http.MethodPost, "/api/setup/test/chat", "", nil), http.StatusUnauthorized)
}

func TestFinish(t *testing.T) {
	e := newEnv(t)

	a := e.wizard(http.MethodPost, "/api/setup/finish", nil)
	want(t, a, http.StatusConflict)
	if steps, _ := a.body["steps"].([]any); len(steps) != 2 || steps[0] != StepAdmin || steps[1] != StepSite {
		t.Errorf("red steps %v", a.body)
	}
	e.makeAdmin()
	want(t, e.wizard(http.MethodPost, "/api/setup/finish", nil), http.StatusConflict)
	e.fillSite()

	a = e.wizard(http.MethodPost, "/api/setup/finish", nil)
	want(t, a, http.StatusOK)

	st, err := e.s.q.GetSetupState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.SetupCompletedAt == nil || !st.SetupCompletedAt.Equal(e.now) || st.TokenCiphertext != nil {
		t.Errorf("state after finish: %+v", st)
	}

	// The wizard is gone, the status stays, and normal routes work.
	want(t, e.wizard(http.MethodGet, "/api/setup", nil), http.StatusNotFound)
	want(t, e.wizard(http.MethodPut, "/api/setup/steps/site", map[string]any{"settings": map[string]any{}}), http.StatusNotFound)
	want(t, e.wizard(http.MethodPost, "/api/setup/finish", nil), http.StatusNotFound)
	if a := e.do(http.MethodGet, "/api/setup/status", "", nil); a.body["completed"] != true {
		t.Errorf("status %v", a.body)
	}
	want(t, e.do(http.MethodGet, "/api/auth/options", "", nil), http.StatusOK)
	want(t, e.do(http.MethodGet, "/api/nothing-here", "", nil, "Accept", "text/html"), http.StatusNotFound)

	// A restart neither makes nor logs a new token.
	e.open(Config{Ready: e.pool.Ping})
	if e.token != "" {
		t.Errorf("token logged after setup: %q", e.token)
	}
	if st, _ := e.s.q.GetSetupState(t.Context()); st.TokenCiphertext != nil {
		t.Error("a token was stored after setup")
	}
	want(t, e.do(http.MethodGet, "/api/auth/options", "", nil), http.StatusOK)
}

func TestFinishOnAnotherBackendOpensTheGate(t *testing.T) {
	e := newEnv(t)
	other, err := Open(t.Context(), e.pool, e.box, e.getenv, Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.q.FinishSetup(t.Context(), e.now); err != nil {
		t.Fatal(err)
	}
	want(t, e.do(http.MethodGet, "/api/auth/options", "", nil), http.StatusOK)
}

func TestOpenPaths(t *testing.T) {
	for p, ok := range map[string]bool{
		"/healthz":                 true,
		"/api/setup":               true,
		"/api/setup/":              true,
		"/api/setup/steps/site":    true,
		"/api/setup/../auth/login": false,
		"/api/setupx":              false,
		"/api/auth/login":          false,
		"/api/auth/me":             true,
		"/":                        false,
	} {
		if open(p) != ok {
			t.Errorf("open(%q) = %v, want %v", p, !ok, ok)
		}
	}
}
