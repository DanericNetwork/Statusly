// Package auth owns accounts and sessions: email and password sign-in,
// the session cookie, double-submit CSRF and the admin and member roles.
//
// Other areas wrap their routes with RequireUser (or RequireAdmin) and
// RequireCSRF:
//
//	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
//		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
//			w.Header().Set("Cache-Control", "no-store")
//			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
//		})
//	}
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Roles.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

const (
	// sessionTTL is how long a session lasts. GET /api/auth/me renews it
	// once less than half is left.
	sessionTTL = 30 * 24 * time.Hour
	// maxUserAgent bounds what a session row keeps of the User-Agent.
	maxUserAgent = 512
)

// User is a signed-in account as handlers see it and as the API returns it.
type User struct {
	ID        int64     `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// IsAdmin reports whether u may manage settings, users and agents.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

func userFrom(row store.User) User {
	return User{ID: row.ID, Email: row.Email, Role: row.Role, CreatedAt: row.CreatedAt}
}

// Config holds what auth reads from the settings. Both are called per
// request, so a settings change applies at once.
type Config struct {
	// SignupOpen reports whether anyone may make an account.
	SignupOpen func() bool
	// Secure reports whether the site is served over https. The cookies
	// then get the Secure flag and the __Host- prefix.
	Secure func() bool
	// Logger receives unexpected errors. Nil means slog.Default().
	Logger *slog.Logger
}

// Auth serves the /api/auth routes and the middleware other areas use.
type Auth struct {
	pool *pgxpool.Pool
	q    *store.Queries
	cfg  Config
	log  *slog.Logger
	now  func() time.Time
	// hashing limits concurrent argon2 runs: each takes 19 MiB.
	hashing chan struct{}
}

// New returns an Auth backed by pool.
func New(pool *pgxpool.Pool, cfg Config) *Auth {
	if cfg.SignupOpen == nil {
		cfg.SignupOpen = func() bool { return false }
	}
	if cfg.Secure == nil {
		cfg.Secure = func() bool { return false }
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Auth{
		pool:    pool,
		q:       store.New(pool),
		cfg:     cfg,
		log:     log,
		now:     time.Now,
		hashing: make(chan struct{}, max(2, runtime.GOMAXPROCS(0))),
	}
}

// hash and verify run argon2 behind the concurrency limit.
func (a *Auth) hash(ctx context.Context, pw string) (string, error) {
	if err := a.acquire(ctx); err != nil {
		return "", err
	}
	defer a.release()
	return hashPassword(pw)
}

func (a *Auth) verify(ctx context.Context, pw, encoded string) (ok, stale bool, err error) {
	if err := a.acquire(ctx); err != nil {
		return false, false, err
	}
	defer a.release()
	return verifyPassword(pw, encoded)
}

func (a *Auth) acquire(ctx context.Context) error {
	select {
	case a.hashing <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Auth) release() { <-a.hashing }

// dummyHash is verified against when an email is unknown, so a sign-in
// takes as long whether or not the account exists.
var dummyHash = func() string {
	h, err := hashPassword("statusly-dummy-password")
	if err != nil {
		panic(err)
	}
	return h
}()

// Cookie names. Over https they get the __Host- prefix, which the browser
// only accepts with Secure, Path=/ and no Domain, so a subdomain can't set
// them.
func (a *Auth) cookieName(base string) string {
	if a.cfg.Secure() {
		return "__Host-" + base
	}
	return base
}

func (a *Auth) sessionCookieName() string { return a.cookieName("statusly_session") }
func (a *Auth) csrfCookieName() string    { return a.cookieName("statusly_csrf") }

func (a *Auth) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration) {
	c := &http.Cookie{ //nolint:gosec // Secure is on whenever the site runs on https; plain http (dev) can't use it
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cfg.Secure(),
		SameSite: http.SameSiteLaxMode,
	}
	if maxAge > 0 {
		c.MaxAge = int(maxAge / time.Second)
		c.Expires = a.now().Add(maxAge)
	} else {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// newToken returns 32 random bytes, base64url.
func newToken() string {
	b := make([]byte, 32)
	// crypto/rand.Read never returns an error; it crashes the program
	// instead when the system has no randomness.
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// validToken reports whether s looks like a token from newToken.
func validToken(s string) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// createSession stores a new session for userID and returns its token.
// The caller sets the cookie with setSessionCookie once the write is
// committed.
func (a *Auth) createSession(ctx context.Context, q *store.Queries, r *http.Request, userID int64) (string, error) {
	now := a.now()
	if err := q.DeleteExpiredUserSessions(ctx, store.DeleteExpiredUserSessionsParams{UserID: userID, Now: now}); err != nil {
		return "", fmt.Errorf("delete expired sessions: %w", err)
	}
	token := newToken()
	ua := r.UserAgent()
	if len(ua) > maxUserAgent {
		ua = strings.ToValidUTF8(ua[:maxUserAgent], "")
	}
	var ip *netip.Addr
	if addr, ok := ClientIP(r); ok {
		ip = &addr
	}
	if err := q.CreateSession(ctx, store.CreateSessionParams{
		TokenHash: tokenHash(token),
		UserID:    userID,
		ExpiresAt: now.Add(sessionTTL),
		Ip:        ip,
		UserAgent: ua,
	}); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return token, nil
}

func (a *Auth) setSessionCookie(w http.ResponseWriter, token string) {
	a.setCookie(w, a.sessionCookieName(), token, sessionTTL)
}

// newCSRF sets a fresh CSRF cookie and returns its token.
func (a *Auth) newCSRF(w http.ResponseWriter) string {
	token := newToken()
	a.setCookie(w, a.csrfCookieName(), token, sessionTTL)
	return token
}

// session is the session a request carries.
type session struct {
	hash      []byte
	user      User
	expiresAt time.Time
}

// errNoSession means the request has no valid session: no cookie, an
// unknown or expired token, or a disabled account.
var errNoSession = errors.New("auth: no session")

func (a *Auth) currentSession(r *http.Request) (session, error) {
	c, err := r.Cookie(a.sessionCookieName())
	if err != nil || !validToken(c.Value) {
		return session{}, errNoSession
	}
	h := tokenHash(c.Value)
	row, err := a.q.GetSessionUser(r.Context(), store.GetSessionUserParams{TokenHash: h, Now: a.now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return session{}, errNoSession
	}
	if err != nil {
		return session{}, fmt.Errorf("read session: %w", err)
	}
	return session{hash: h, user: userFrom(row.User), expiresAt: row.ExpiresAt}, nil
}

// ClientIP returns the visitor's address. Caddy sends exactly one
// X-Forwarded-For entry, so the last entry is the one it wrote; without the
// header the connection's address is used.
func ClientIP(r *http.Request) (netip.Addr, bool) {
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		last := xff[len(xff)-1]
		if i := strings.LastIndexByte(last, ','); i >= 0 {
			last = last[i+1:]
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(last)); err == nil {
			return addr.Unmap(), true
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
