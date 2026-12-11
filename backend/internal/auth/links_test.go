package auth

import (
	"bytes"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/mail"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// withEmail sets up email for e: an SMTP server and From address from the
// environment, and a public URL for the links. Mail only reaches the
// outbox; nothing is sent.
func (e *env) withEmail() *env {
	e.t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		e.t.Fatal(err)
	}
	vars := map[string]string{"SMTP_HOST": "smtp.example.com", "SMTP_FROM": "status@example.com"}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, err := settings.Open(e.t.Context(), e.pool, box, func(k string) string { return vars[k] }, discard)
	if err != nil {
		e.t.Fatal(err)
	}
	e.a.cfg.Mail = mail.New(e.pool, cfg, discard)
	e.a.cfg.PublicURL = func() string { return "https://status.example.com/" }
	return e
}

type sentMail struct {
	to, subject, text string
}

// takeMail returns the mail in the outbox and empties it.
func (e *env) takeMail() []sentMail {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), "DELETE FROM outbox RETURNING to_address, subject, text_body")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []sentMail
	for rows.Next() {
		var m sentMail
		if err := rows.Scan(&m.to, &m.subject, &m.text); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

var linkPattern = regexp.MustCompile(`https://status\.example\.com(/[a-z/-]+)#token=([A-Za-z0-9_-]{43})\s`)

// requestLink asks for a link of the given kind ("login-link" or
// "password-reset") for email and returns the token from the one mail it
// sent.
func (e *env) requestLink(kind, email, wantPath string) string {
	e.t.Helper()
	b := e.browser()
	b.fetchCSRF()
	want(e.t, b.do("POST", "/api/auth/"+kind, map[string]string{"email": email}), 202, "")
	mails := e.takeMail()
	if len(mails) != 1 || mails[0].to != strings.ToLower(strings.TrimSpace(email)) {
		e.t.Fatalf("mails = %+v", mails)
	}
	m := linkPattern.FindStringSubmatch(mails[0].text)
	if m == nil || m[1] != wantPath {
		e.t.Fatalf("no %s link in %q", wantPath, mails[0].text)
	}
	return m[2]
}

func TestLinksNeedEmail(t *testing.T) {
	e := newEnv(t)
	e.createUser("ada@example.com", RoleMember)
	b := e.browser()
	b.fetchCSRF()
	if got := b.do("GET", "/api/auth/options", nil); got.body["email_links"] != false {
		t.Errorf("options = %v", got.body)
	}
	for _, kind := range []string{"login-link", "password-reset"} {
		want(t, b.do("POST", "/api/auth/"+kind, map[string]string{"email": "ada@example.com"}), 409, "email_links_off")
	}

	e.withEmail()
	if got := b.do("GET", "/api/auth/options", nil); got.body["email_links"] != true {
		t.Errorf("options = %v", got.body)
	}
	b.csrf = ""
	want(t, b.do("POST", "/api/auth/login-link", map[string]string{"email": "ada@example.com"}), 403, "csrf_invalid")
}

func TestLoginLink(t *testing.T) {
	e := newEnv(t).withEmail()
	e.createUser("ada@example.com", RoleMember)
	token := e.requestLink("login-link", " Ada@Example.com ", "/login/link")

	// A login token doesn't reset a password.
	b := e.browser()
	b.fetchCSRF()
	got := b.do("POST", "/api/auth/password-reset/use", map[string]string{"token": token, "password": "a brand new passphrase"})
	want(t, got, 400, "link_invalid")

	got = b.do("POST", "/api/auth/login-link/use", map[string]string{"token": token})
	want(t, got, 200, "")
	if got.body["user"].(map[string]any)["email"] != "ada@example.com" || got.body["csrf_token"] == "" {
		t.Errorf("answer = %v", got.body)
	}
	want(t, b.do("GET", "/api/auth/me", nil), 200, "")

	// The link works once.
	other := e.browser()
	other.fetchCSRF()
	want(t, other.do("POST", "/api/auth/login-link/use", map[string]string{"token": token}), 400, "link_invalid")
	want(t, other.do("POST", "/api/auth/login-link/use", map[string]string{"token": "not a token"}), 400, "link_invalid")
	want(t, other.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
}

func TestLinkExpiry(t *testing.T) {
	e := newEnv(t).withEmail()
	e.createUser("ada@example.com", RoleMember)
	early := e.requestLink("login-link", "ada@example.com", "/login/link")
	late := e.requestLink("login-link", "ada@example.com", "/login/link")
	b := e.browser()
	b.fetchCSRF()

	e.now = e.now.Add(15*time.Minute - time.Second)
	want(t, b.do("POST", "/api/auth/login-link/use", map[string]string{"token": early}), 200, "")
	e.now = e.now.Add(time.Second)
	want(t, b.do("POST", "/api/auth/login-link/use", map[string]string{"token": late}), 400, "link_invalid")

	if err := e.a.PruneAuthTokens(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM auth_tokens").Scan(&n); err != nil || n != 0 {
		t.Errorf("after pruning %d links are left (%v)", n, err)
	}
}

// The answer is the same for every address, and only an active account
// gets mail.
func TestLinkRequestsTellNothing(t *testing.T) {
	e := newEnv(t).withEmail()
	ada := e.createUser("ada@example.com", RoleMember)
	disabled := true
	if _, err := e.a.q.UpdateUser(t.Context(), store.UpdateUserParams{Disabled: &disabled, Now: e.now, ID: ada.ID}); err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	b.fetchCSRF()
	for _, kind := range []string{"login-link", "password-reset"} {
		for _, email := range []string{"nobody@example.com", "ada@example.com"} {
			got := b.do("POST", "/api/auth/"+kind, map[string]string{"email": email})
			want(t, got, 202, "")
		}
		want(t, b.do("POST", "/api/auth/"+kind, map[string]string{"email": "not an address"}), 422, "")
	}
	if mails := e.takeMail(); len(mails) != 0 {
		t.Errorf("mails = %+v", mails)
	}
}

func TestLinkRequestLimit(t *testing.T) {
	e := newEnv(t).withEmail()
	e.createUser("ada@example.com", RoleMember)
	b := e.browser()
	b.fetchCSRF()
	for range maxOpenLinks + 2 {
		want(t, b.do("POST", "/api/auth/login-link", map[string]string{"email": "ada@example.com"}), 202, "")
	}
	if n := len(e.takeMail()); n != maxOpenLinks {
		t.Errorf("%d mails, want %d", n, maxOpenLinks)
	}
	// Resets count apart from sign-in links.
	e.requestLink("password-reset", "ada@example.com", "/reset-password")
	// Once the links expire, new ones go out again.
	e.now = e.now.Add(linkTTL)
	e.requestLink("login-link", "ada@example.com", "/login/link")
}

func TestPasswordReset(t *testing.T) {
	e := newEnv(t).withEmail()
	e.createUser("ada@example.com", RoleMember)
	phone := e.signedIn("ada@example.com")
	loginToken := e.requestLink("login-link", "ada@example.com", "/login/link")
	token := e.requestLink("password-reset", "ada@example.com", "/reset-password")

	b := e.browser()
	b.fetchCSRF()
	// A refused password doesn't use up the link.
	got := b.do("POST", "/api/auth/password-reset/use", map[string]string{"token": token, "password": "short"})
	want(t, got, 422, "")
	if got.body["fields"].(map[string]any)["password"] == nil {
		t.Errorf("answer = %v", got.body)
	}

	const newPassword = "a brand new passphrase"
	got = b.do("POST", "/api/auth/password-reset/use", map[string]string{"token": token, "password": newPassword})
	want(t, got, 200, "")
	want(t, b.do("GET", "/api/auth/me", nil), 200, "")
	want(t, b.do("POST", "/api/auth/password-reset/use", map[string]string{"token": token, "password": newPassword}), 400, "link_invalid")

	// Every other session ended, and so did the open sign-in link.
	want(t, phone.do("GET", "/api/auth/me", nil), 401, "unauthenticated")
	phone.fetchCSRF()
	want(t, phone.do("POST", "/api/auth/login-link/use", map[string]string{"token": loginToken}), 400, "link_invalid")
	want(t, phone.login("ada@example.com", testPassword), 401, "invalid_credentials")
	want(t, phone.login("ada@example.com", newPassword), 200, "")
}

// A password change, a temporary password and a disabled account void the
// open links.
func TestLinksVoided(t *testing.T) {
	e := newEnv(t).withEmail()
	e.createUser("root@example.com", RoleAdmin)
	ada := e.createUser("ada@example.com", RoleMember)
	admin := e.signedIn("root@example.com")
	b := e.browser()
	b.fetchCSRF()
	use := func(token string) answer {
		return b.do("POST", "/api/auth/login-link/use", map[string]string{"token": token})
	}

	token := e.requestLink("login-link", "ada@example.com", "/login/link")
	self := e.signedIn("ada@example.com")
	want(t, self.do("POST", "/api/auth/password", map[string]string{"current_password": testPassword, "password": "a brand new passphrase"}), 200, "")
	want(t, use(token), 400, "link_invalid")

	token = e.requestLink("password-reset", "ada@example.com", "/reset-password")
	want(t, admin.do("POST", userPath(ada)+"/password", nil), 200, "")
	got := b.do("POST", "/api/auth/password-reset/use", map[string]string{"token": token, "password": "another new passphrase"})
	want(t, got, 400, "link_invalid")

	token = e.requestLink("login-link", "ada@example.com", "/login/link")
	want(t, admin.do("PATCH", userPath(ada), map[string]any{"disabled": true}), 200, "")
	want(t, admin.do("PATCH", userPath(ada), map[string]any{"disabled": false}), 200, "")
	want(t, use(token), 400, "link_invalid")
}
