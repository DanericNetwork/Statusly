package auth

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// browserAt is a browser with a CSRF token, coming from ip.
func (e *env) browserAt(ip string) *browser {
	b := e.browser()
	b.ip = ip
	b.fetchCSRF()
	return b
}

func (e *env) countAttempts(where string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*) FROM login_attempts WHERE "+where, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func wantRetryAfter(t *testing.T, got answer, want time.Duration) {
	t.Helper()
	secs, err := strconv.Atoi(got.header.Get("Retry-After"))
	if err != nil || time.Duration(secs)*time.Second != want {
		t.Errorf("Retry-After = %q, want %d", got.header.Get("Retry-After"), int(want/time.Second))
	}
}

func TestLoginThrottlePerEmail(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	first := e.browserAt("203.0.113.1")

	start := e.now
	for i := range loginLimitEmail {
		e.now = start.Add(time.Duration(i) * time.Second)
		want(t, first.login("ada@example.com", "wrong password!"), 401, "invalid_credentials")
	}

	// The 11th, from a different IP and with the right password, gets 429.
	other := e.browserAt("198.51.100.9")
	e.now = start.Add(time.Minute)
	got := other.login("ADA@example.com", testPassword)
	want(t, got, 429, "too_many_attempts")
	// The oldest failure ages out at start+15m.
	wantRetryAfter(t, got, LoginWindow-time.Minute)
	if other.sessionCookie() != nil {
		t.Error("a throttled sign-in set a session cookie")
	}
	// Refused attempts aren't stored, so they don't extend the block.
	if n := e.countAttempts("email = $1", "ada@example.com"); n != loginLimitEmail {
		t.Errorf("attempts stored = %d, want %d", n, loginLimitEmail)
	}

	// Once the oldest failure is out of the window, one more try is allowed.
	e.now = start.Add(LoginWindow)
	want(t, other.login("ada@example.com", testPassword), 200, "")
	// A success clears the email's failures.
	if n := e.countAttempts("email = $1", "ada@example.com"); n != 0 {
		t.Errorf("attempts after success = %d, want 0", n)
	}
}

func TestLoginThrottleUnknownEmail(t *testing.T) {
	e := newEnv(t)
	b := e.browserAt("203.0.113.1")
	for range loginLimitEmail {
		want(t, b.login("nobody@example.com", testPassword), 401, "invalid_credentials")
	}
	// An unknown email is throttled the same way, so 429 doesn't tell
	// whether an account exists.
	want(t, b.login("nobody@example.com", testPassword), 429, "too_many_attempts")
}

func TestLoginSuccessKeepsOtherEmailsCounted(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	e.createUser("bob@example.com", RoleMember)
	b := e.browserAt("203.0.113.1")

	for range loginLimitEmail {
		want(t, b.login("ada@example.com", "wrong password!"), 401, "invalid_credentials")
	}
	// Bob signs in from the same IP: Ada's counter stays.
	want(t, b.login("bob@example.com", testPassword), 200, "")
	want(t, b.login("ada@example.com", testPassword), 429, "too_many_attempts")
}

func TestLoginSuccessResetsOwnEmail(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	b := e.browserAt("203.0.113.1")

	for range loginLimitEmail - 1 {
		want(t, b.login("ada@example.com", "wrong password!"), 401, "invalid_credentials")
	}
	want(t, b.login("ada@example.com", testPassword), 200, "")
	// A fresh allowance after signing in.
	for range loginLimitEmail {
		want(t, b.login("ada@example.com", "wrong password!"), 401, "invalid_credentials")
	}
	want(t, b.login("ada@example.com", "wrong password!"), 429, "too_many_attempts")
}

func TestLoginThrottlePerIP(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	attacker := e.browserAt("203.0.113.66")

	// Spread over many emails, so no email reaches its own limit.
	for i := range loginLimitIP {
		want(t, attacker.login(fmt.Sprintf("user%d@example.com", i), "wrong password!"), 401, "invalid_credentials")
	}
	got := attacker.login("ada@example.com", testPassword)
	want(t, got, 429, "too_many_attempts")
	wantRetryAfter(t, got, LoginWindow)

	// Another IP isn't affected.
	want(t, e.browserAt("198.51.100.9").login("ada@example.com", testPassword), 200, "")
}

func TestLoginThrottleLongEmail(t *testing.T) {
	e := newEnv(t)
	b := e.browserAt("203.0.113.1")
	long := strings.Repeat("a", 10_000) + "@example.com"
	want(t, b.login(long, testPassword), 401, "invalid_credentials")
	if n := e.countAttempts("length(email) = $1", maxEmailLength); n != 1 {
		t.Errorf("stored email not cut to %d bytes", maxEmailLength)
	}
}

func TestPruneLoginAttempts(t *testing.T) {
	e := newEnv(t)
	b := e.browserAt("203.0.113.1")
	start := e.now
	want(t, b.login("old@example.com", testPassword), 401, "invalid_credentials")
	e.now = start.Add(LoginWindow / 2)
	want(t, b.login("new@example.com", testPassword), 401, "invalid_credentials")

	e.now = start.Add(LoginWindow)
	if err := e.a.PruneLoginAttempts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.countAttempts("email = 'old@example.com'"); n != 0 {
		t.Errorf("old attempts left = %d", n)
	}
	if n := e.countAttempts("email = 'new@example.com'"); n != 1 {
		t.Errorf("recent attempts left = %d, want 1", n)
	}
}
