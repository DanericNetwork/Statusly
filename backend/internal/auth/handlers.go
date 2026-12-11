package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// maxEmailLength is the longest address SMTP allows.
const maxEmailLength = 254

// Routes returns the /api/auth routes.
func (a *Auth) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/auth/csrf":                http.HandlerFunc(a.serveCSRF),
		"GET /api/auth/me":                  http.HandlerFunc(a.serveMe),
		"GET /api/auth/options":             http.HandlerFunc(a.serveOptions),
		"POST /api/auth/signup":             a.RequireCSRF(http.HandlerFunc(a.serveSignup)),
		"POST /api/auth/login":              a.RequireCSRF(http.HandlerFunc(a.serveLogin)),
		"POST /api/auth/login-link":         a.RequireCSRF(http.HandlerFunc(a.serveLoginLinkRequest)),
		"POST /api/auth/login-link/use":     a.RequireCSRF(http.HandlerFunc(a.serveLoginLinkUse)),
		"POST /api/auth/password-reset":     a.RequireCSRF(http.HandlerFunc(a.servePasswordResetRequest)),
		"POST /api/auth/password-reset/use": a.RequireCSRF(http.HandlerFunc(a.servePasswordResetUse)),
		"POST /api/auth/logout":             a.RequireCSRF(http.HandlerFunc(a.serveLogout)),
		"POST /api/auth/password": a.RequireUser(func(w http.ResponseWriter, r *http.Request, u User) {
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				a.servePassword(w, r, u)
			})).ServeHTTP(w, r)
		}),
	}
}

type userAnswer struct {
	User      User   `json:"user"`
	CSRFToken string `json:"csrf_token,omitempty"`
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// serveCSRF returns the CSRF token, setting the cookie when there is none
// yet. An existing token is kept, so other open tabs keep working.
func (a *Auth) serveCSRF(w http.ResponseWriter, r *http.Request) {
	token := ""
	if c, err := r.Cookie(a.csrfCookieName()); err == nil && validToken(c.Value) {
		token = c.Value
	} else {
		token = a.newCSRF(w)
	}
	writeJSON(w, http.StatusOK, map[string]string{"csrf_token": token})
}

func (a *Auth) serveOptions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"email_links": a.emailLinks(),
		"signup_open": a.cfg.SignupOpen(),
		"site_name":   a.cfg.SiteName(),
	})
}

// serveMe returns the signed-in user and renews the session once less than
// half of it is left.
func (a *Auth) serveMe(w http.ResponseWriter, r *http.Request) {
	s, ok := a.mustSession(w, r)
	if !ok {
		return
	}
	now := a.now()
	if s.expiresAt.Sub(now) < sessionTTL/2 {
		err := a.q.ExtendSession(r.Context(), store.ExtendSessionParams{TokenHash: s.hash, ExpiresAt: now.Add(sessionTTL)})
		if err != nil {
			a.internalError(w, r, fmt.Errorf("extend session: %w", err))
			return
		}
		c, _ := r.Cookie(a.sessionCookieName()) // present: mustSession found it
		a.setSessionCookie(w, c.Value)
	}
	writeJSON(w, http.StatusOK, userAnswer{User: s.user})
}

func (a *Auth) serveSignup(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.SignupOpen() {
		writeError(w, http.StatusForbidden, apiError{Error: "Sign-up is closed. Ask an admin for an account.", Code: "signup_closed"})
		return
	}
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	email, emailErr := normalizeEmail(in.Email)
	fields := map[string]string{}
	if emailErr != "" {
		fields["email"] = emailErr
	}
	if msg := checkPassword(in.Password); msg != "" {
		fields["password"] = msg
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	hash, err := a.hash(r.Context(), in.Password)
	if err != nil {
		a.internalError(w, r, err)
		return
	}

	var user store.User
	var token string
	err = a.inTx(r.Context(), func(q *store.Queries) error {
		var err error
		user, err = q.CreateUser(r.Context(), store.CreateUserParams{Email: email, PasswordHash: hash, Role: RoleMember})
		if err != nil {
			return err
		}
		token, err = a.createSession(r.Context(), q, r, user.ID)
		return err
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		writeError(w, http.StatusConflict, apiError{
			Error:  "An account with this email already exists.",
			Fields: map[string]string{"email": "An account with this email already exists."},
			Code:   "email_taken",
		})
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, token)
	writeJSON(w, http.StatusCreated, userAnswer{User: userFrom(user), CSRFToken: a.newCSRF(w)})
}

func (a *Auth) serveLogin(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	email, _ := normalizeEmail(in.Email)
	if err := a.beginLogin(r.Context(), r, email); err != nil {
		if t, ok := errors.AsType[errThrottled](err); ok {
			writeThrottled(w, t)
			return
		}
		a.internalError(w, r, err)
		return
	}
	user, err := a.q.GetUserByEmail(r.Context(), email)
	found := err == nil && user.DisabledAt == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		a.internalError(w, r, fmt.Errorf("read user: %w", err))
		return
	}
	stored := dummyHash
	if found {
		stored = user.PasswordHash
	}
	// Always run argon2, so the answer takes as long for an unknown email.
	ok, stale, err := a.verify(r.Context(), in.Password, stored)
	if err != nil && !errors.Is(err, errBadHash) {
		a.internalError(w, r, err)
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "stored password hash is malformed", "user_id", user.ID)
	}
	if !found || !ok {
		writeError(w, http.StatusUnauthorized, apiError{Error: "Wrong email or password.", Code: "invalid_credentials"})
		return
	}
	a.loginSucceeded(r.Context(), email)
	if stale {
		a.rehash(r.Context(), user.ID, in.Password)
	}

	// Signing in replaces whatever session the browser had.
	if old, err := a.currentSession(r); err == nil {
		if err := a.q.DeleteSession(r.Context(), old.hash); err != nil {
			a.internalError(w, r, fmt.Errorf("delete old session: %w", err))
			return
		}
	}
	token, err := a.createSession(r.Context(), a.q, r, user.ID)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, userAnswer{User: userFrom(user), CSRFToken: a.newCSRF(w)})
}

// rehash stores a hash with the current parameters. A failure only means
// the old hash stays, so it is logged, not returned.
func (a *Auth) rehash(ctx context.Context, userID int64, pw string) {
	hash, err := a.hash(ctx, pw)
	if err == nil {
		err = a.q.SetUserPassword(ctx, store.SetUserPasswordParams{ID: userID, PasswordHash: hash})
	}
	if err != nil {
		a.log.WarnContext(ctx, "could not upgrade a password hash", "user_id", userID, "error", err)
	}
}

// serveLogout ends the request's session, if any, and clears the cookie.
// It answers 200 even when there was no session.
func (a *Auth) serveLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(a.sessionCookieName()); err == nil && validToken(c.Value) {
		if err := a.q.DeleteSession(r.Context(), tokenHash(c.Value)); err != nil {
			a.internalError(w, r, fmt.Errorf("delete session: %w", err))
			return
		}
	}
	a.setCookie(w, a.sessionCookieName(), "", 0)
	writeJSON(w, http.StatusOK, map[string]string{"csrf_token": a.newCSRF(w)})
}

type passwordChange struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
}

// servePassword changes the user's password, ends every session of the
// user, this one included, voids open links and answers with a new session.
func (a *Auth) servePassword(w http.ResponseWriter, r *http.Request, u User) {
	var in passwordChange
	if !readJSON(w, r, &in) {
		return
	}
	if msg := checkPassword(in.Password); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"password": msg}})
		return
	}
	row, err := a.q.GetUser(r.Context(), u.ID)
	if err != nil {
		a.internalError(w, r, fmt.Errorf("read user: %w", err))
		return
	}
	ok, _, err := a.verify(r.Context(), in.CurrentPassword, row.PasswordHash)
	if err != nil && !errors.Is(err, errBadHash) {
		a.internalError(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error:  "Check the highlighted fields.",
			Fields: map[string]string{"current_password": "This is not your current password."},
			Code:   "wrong_password",
		})
		return
	}
	hash, err := a.hash(r.Context(), in.Password)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	var token string
	err = a.inTx(r.Context(), func(q *store.Queries) error {
		if err := q.SetUserPassword(r.Context(), store.SetUserPasswordParams{ID: u.ID, PasswordHash: hash}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if err := endAccess(r.Context(), q, u.ID); err != nil {
			return err
		}
		var err error
		token, err = a.createSession(r.Context(), q, r, u.ID)
		return err
	})
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, userAnswer{User: u})
}

// inTx runs f in a transaction.
func (a *Auth) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		return f(a.q.WithTx(tx))
	})
}

// normalizeEmail trims and lowercases an address and checks it. It returns
// a message for the email field when the address is not usable.
func normalizeEmail(raw string) (email, problem string) {
	email = strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", "Enter your email address."
	}
	if len(email) > maxEmailLength {
		return email, "This email address is too long."
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || !strings.Contains(email[strings.LastIndexByte(email, '@'):], ".") {
		return email, "Enter a valid email address."
	}
	return email, ""
}
