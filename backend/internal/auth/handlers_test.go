package auth

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const testPassword = "correct horse battery"

var baseURL, _ = url.Parse("http://statusly.test")

// env is one Auth on a fresh database, with a clock the test moves.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	a      *Auth
	h      http.Handler
	now    time.Time
	signup bool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, pool: dbtest.EmptyDB(t), now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	e.a = New(e.pool, Config{
		SignupOpen: func() bool { return e.signup },
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	e.a.now = func() time.Time { return e.now }

	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{e.a.Routes(), e.a.AdminRoutes()} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	mux.Handle("GET /api/admin/thing", e.a.RequireAdmin(func(w http.ResponseWriter, _ *http.Request, _ User) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	e.h = mux
	return e
}

// createUser stores an account with testPassword.
func (e *env) createUser(email, role string) store.User {
	e.t.Helper()
	hash, err := hashPassword(testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.a.q.CreateUser(e.t.Context(), store.CreateUserParams{Email: email, PasswordHash: hash, Role: role})
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// browser is one cookie jar talking to the handler in process, so the
// clock and the handler share a goroutine.
type browser struct {
	e    *env
	c    *http.Client
	csrf string
	// ip, when set, is sent as X-Forwarded-For, as Caddy would.
	ip string
}

func (e *env) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{e: e, c: &http.Client{Jar: jar, Transport: inProcess{e.h}}}
}

type inProcess struct{ h http.Handler }

func (p inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, r)
	resp := rec.Result()
	resp.Request = r
	return resp, nil
}

type answer struct {
	status int
	header http.Header
	body   map[string]any
}

func (b *browser) do(method, path string, body any) answer {
	b.e.t.Helper()
	var r io.Reader = http.NoBody
	if body != nil {
		buf, _ := json.Marshal(body)
		r = bytes.NewReader(buf)
	}
	req, _ := http.NewRequestWithContext(b.e.t.Context(), method, baseURL.String()+path, r)
	if b.csrf != "" {
		req.Header.Set(CSRFHeader, b.csrf)
	}
	if b.ip != "" {
		req.Header.Set("X-Forwarded-For", b.ip)
	}
	resp, err := b.c.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := answer{status: resp.StatusCode, header: resp.Header}
	_ = json.NewDecoder(resp.Body).Decode(&out.body)
	if tok, ok := out.body["csrf_token"].(string); ok {
		b.csrf = tok
	}
	return out
}

func (b *browser) fetchCSRF() {
	b.e.t.Helper()
	if got := b.do("GET", "/api/auth/csrf", nil); got.status != 200 || b.csrf == "" {
		b.e.t.Fatalf("csrf: %d %v", got.status, got.body)
	}
}

func (b *browser) login(email, password string) answer {
	b.e.t.Helper()
	return b.do("POST", "/api/auth/login", map[string]string{"email": email, "password": password})
}

func (b *browser) sessionCookie() *http.Cookie {
	for _, c := range b.c.Jar.Cookies(baseURL) {
		if c.Name == "statusly_session" {
			return c
		}
	}
	return nil
}

func want(t *testing.T, got answer, status int, code string) {
	t.Helper()
	if got.status != status {
		t.Fatalf("status = %d, want %d (body %v)", got.status, status, got.body)
	}
	if code != "" && got.body["code"] != code {
		t.Fatalf("code = %v, want %s", got.body["code"], code)
	}
}

func TestSignupClosed(t *testing.T) {
	e := newEnv(t)
	b := e.browser()
	b.fetchCSRF()
	got := b.do("POST", "/api/auth/signup", map[string]string{"email": "ada@example.com", "password": testPassword})
	want(t, got, 403, "signup_closed")
	if opts := b.do("GET", "/api/auth/options", nil); opts.body["signup_open"] != false || opts.body["email_links"] != false || opts.body["site_name"] != "Statusly" {
		t.Errorf("options = %v", opts.body)
	}
}

func TestSignup(t *testing.T) {
	e := newEnv(t)
	e.signup = true
	b := e.browser()
	b.fetchCSRF()
	first := b.csrf

	got := b.do("POST", "/api/auth/signup", map[string]string{"email": "short@example.com", "password": "short"})
	want(t, got, 422, "")
	if fields, _ := got.body["fields"].(map[string]any); fields["password"] == nil {
		t.Errorf("fields = %v, want a password message", got.body["fields"])
	}

	got = b.do("POST", "/api/auth/signup", map[string]string{"email": " Ada@Example.com", "password": testPassword})
	want(t, got, 201, "")
	user, _ := got.body["user"].(map[string]any)
	if user["email"] != "ada@example.com" || user["role"] != RoleMember {
		t.Errorf("user = %v", user)
	}
	if b.csrf == first {
		t.Error("sign-up did not answer with a new CSRF token")
	}
	want(t, b.do("GET", "/api/auth/me", nil), 200, "")

	other := e.browser()
	other.fetchCSRF()
	got = other.do("POST", "/api/auth/signup", map[string]string{"email": "ADA@example.com", "password": testPassword})
	want(t, got, 409, "email_taken")
}

func TestCSRF(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	b := e.browser()

	// No cookie and no header.
	want(t, b.login("ada@example.com", testPassword), 403, "csrf_invalid")

	// A header that doesn't match the cookie.
	b.fetchCSRF()
	valid := b.csrf
	b.csrf = newToken()
	want(t, b.login("ada@example.com", testPassword), 403, "csrf_invalid")

	// GET passes without a token.
	b.csrf = ""
	want(t, b.do("GET", "/api/auth/me", nil), 401, "unauthenticated")

	// GET /api/auth/csrf keeps an existing token.
	b.fetchCSRF()
	if b.csrf != valid {
		t.Error("GET /api/auth/csrf replaced a valid token")
	}
	want(t, b.login("ada@example.com", testPassword), 200, "")
}

func TestLoginLogout(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	b := e.browser()
	b.fetchCSRF()

	want(t, b.login("ada@example.com", "wrong password!"), 401, "invalid_credentials")
	want(t, b.login("nobody@example.com", testPassword), 401, "invalid_credentials")
	want(t, b.do("GET", "/api/auth/me", nil), 401, "unauthenticated")

	before := b.csrf
	got := b.login("ADA@example.com", testPassword)
	want(t, got, 200, "")
	if b.csrf == before {
		t.Error("login did not answer with a new CSRF token")
	}
	c := b.sessionCookie()
	if c == nil {
		t.Fatal("no session cookie")
	}
	if got.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", got.header.Get("Cache-Control"))
	}
	me := b.do("GET", "/api/auth/me", nil)
	want(t, me, 200, "")
	if u, _ := me.body["user"].(map[string]any); u["email"] != "ada@example.com" {
		t.Errorf("me = %v", me.body)
	}

	// The session row keeps the hash, not the token.
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions WHERE token_hash = $1", tokenHash(c.Value)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("session rows by hash = %d, %v", n, err)
	}

	before = b.csrf
	want(t, b.do("POST", "/api/auth/logout", nil), 200, "")
	if b.csrf == before {
		t.Error("logout did not answer with a new CSRF token")
	}
	want(t, b.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions").Scan(&n); err != nil || n != 0 {
		t.Errorf("sessions after logout = %d, %v", n, err)
	}

	// Logging out again, without a session, still works.
	want(t, b.do("POST", "/api/auth/logout", nil), 200, "")
}

func TestSessionExpiry(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	b := e.browser()
	b.fetchCSRF()
	want(t, b.login("ada@example.com", testPassword), 200, "")

	// Before halfway, /me leaves the session as it is.
	e.now = e.now.Add(10 * 24 * time.Hour)
	got := b.do("GET", "/api/auth/me", nil)
	want(t, got, 200, "")
	if len(got.header.Values("Set-Cookie")) != 0 {
		t.Error("/me set a cookie before halfway")
	}

	// Past halfway, it extends it by a full term from now.
	e.now = e.now.Add(6 * 24 * time.Hour) // day 16
	got = b.do("GET", "/api/auth/me", nil)
	want(t, got, 200, "")
	if len(got.header.Values("Set-Cookie")) != 1 {
		t.Errorf("/me past halfway set cookies %v, want the session cookie", got.header.Values("Set-Cookie"))
	}
	var expires time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT expires_at FROM sessions").Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(e.now.Add(sessionTTL)) {
		t.Errorf("expires_at = %v, want %v", expires, e.now.Add(sessionTTL))
	}

	// Day 45: still valid thanks to the extension (it ends on day 46).
	e.now = e.now.Add(29 * 24 * time.Hour)
	want(t, b.do("GET", "/api/auth/me", nil), 200, "")

	// A session left alone past its end is gone.
	e.now = e.now.Add(31 * 24 * time.Hour)
	want(t, b.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
}

func TestPasswordChange(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	laptop, phone := e.browser(), e.browser()
	for _, b := range []*browser{laptop, phone} {
		b.fetchCSRF()
		want(t, b.login("ada@example.com", testPassword), 200, "")
	}
	oldCookie := laptop.sessionCookie().Value

	const newPassword = "a much better passphrase"
	got := laptop.do("POST", "/api/auth/password", map[string]string{"current_password": "not it at all", "password": newPassword})
	want(t, got, 422, "wrong_password")
	got = laptop.do("POST", "/api/auth/password", map[string]string{"current_password": testPassword, "password": "short"})
	want(t, got, 422, "")

	// Without CSRF the change is refused.
	token := laptop.csrf
	laptop.csrf = ""
	want(t, laptop.do("POST", "/api/auth/password", map[string]string{"current_password": testPassword, "password": newPassword}), 403, "csrf_invalid")
	laptop.csrf = token

	got = laptop.do("POST", "/api/auth/password", map[string]string{"current_password": testPassword, "password": newPassword})
	want(t, got, 200, "")
	if laptop.sessionCookie().Value == oldCookie {
		t.Error("the password change did not answer with a new session")
	}
	want(t, laptop.do("GET", "/api/auth/me", nil), 200, "")
	want(t, phone.do("GET", "/api/auth/me", nil), 401, "unauthenticated")

	want(t, phone.login("ada@example.com", testPassword), 401, "invalid_credentials")
	want(t, phone.login("ada@example.com", newPassword), 200, "")
}

func TestPasswordChangeSignedOut(t *testing.T) {
	e := newEnv(t)
	b := e.browser()
	b.fetchCSRF()
	got := b.do("POST", "/api/auth/password", map[string]string{"current_password": testPassword, "password": "whatever12345"})
	want(t, got, 401, "unauthenticated")
}

func TestRoleAndDisable(t *testing.T) {
	e := newEnv(t)
	u := e.createUser("ada@example.com", RoleMember)
	b := e.browser()
	b.fetchCSRF()
	want(t, b.login("ada@example.com", testPassword), 200, "")
	want(t, b.do("GET", "/api/admin/thing", nil), 403, "admin_only")

	// A role change applies to the open session at once.
	if _, err := e.pool.Exec(t.Context(), "UPDATE users SET role = 'admin' WHERE id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	want(t, b.do("GET", "/api/admin/thing", nil), 200, "")

	// A disabled account loses its session and can't sign in.
	if _, err := e.pool.Exec(t.Context(), "UPDATE users SET disabled_at = now() WHERE id = $1", u.ID); err != nil {
		t.Fatal(err)
	}
	want(t, b.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	want(t, b.login("ada@example.com", testPassword), 401, "invalid_credentials")
}

func TestLoginUpgradesStaleHash(t *testing.T) {
	e := newEnv(t)
	u := e.createUser("ada@example.com", RoleMember)
	if err := e.a.q.SetUserPassword(t.Context(), store.SetUserPasswordParams{ID: u.ID, PasswordHash: oldHash(testPassword)}); err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	b.fetchCSRF()
	want(t, b.login("ada@example.com", testPassword), 200, "")
	row, err := e.a.q.GetUser(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(row.PasswordHash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash after login = %q, want the current parameters", row.PasswordHash)
	}
}

// Over https the cookies get the __Host- prefix and Secure.
func TestSecureCookies(t *testing.T) {
	a := New(nil, Config{Secure: func() bool { return true }})
	rec := httptest.NewRecorder()
	a.serveCSRF(rec, httptest.NewRequest("GET", "/api/auth/csrf", nil))
	c := rec.Result().Cookies()
	if len(c) != 1 || c[0].Name != "__Host-statusly_csrf" || !c[0].Secure || !c[0].HttpOnly ||
		c[0].Path != "/" || c[0].SameSite != http.SameSiteLaxMode {
		t.Errorf("cookies = %+v", c)
	}
	if got := a.sessionCookieName(); got != "__Host-statusly_session" {
		t.Errorf("session cookie = %q", got)
	}
}
