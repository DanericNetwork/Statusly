package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Sign-in links and password resets. Each starts with a request route that
// takes an email address and mails a link, and ends with a route that takes
// the token from that link. The token sits in the link's fragment
// (/login/link#token=…, /reset-password#token=…), so it stays out of server
// logs and Referer headers, and the page posts it only when the user clicks,
// so a mail scanner that opens the link doesn't use it up.
//
// They are offered only once email is set up. Without email, an admin sets
// a temporary password instead.

const (
	// linkTTL is how long a link works.
	linkTTL = 15 * time.Minute
	// maxOpenLinks bounds the working links per account and kind. Past it
	// a request mails nothing, so the request routes can't flood someone's
	// inbox.
	maxOpenLinks = 3
)

// linkKind is a kind of link: its purpose in auth_tokens, its mail
// template and the web app page it opens.
type linkKind struct {
	purpose  string
	template string
	path     string
}

var (
	loginLink = linkKind{purpose: "login", template: "login_link", path: "/login/link"}
	resetLink = linkKind{purpose: "reset", template: "password_reset", path: "/reset-password"}
)

// linkMail is the .Data of the link mails.
type linkMail struct {
	URL     string
	Minutes int
}

// errLinkInvalid means a token is unknown, used, expired or for a disabled
// account.
var errLinkInvalid = errors.New("auth: the link is invalid, used or expired")

// emailLinks reports whether sign-in links and password resets are on:
// email is set up and there is a public URL for the links to point to.
func (a *Auth) emailLinks() bool {
	return a.cfg.Mail != nil && a.cfg.Mail.Configured() && a.cfg.PublicURL() != ""
}

type linkRequest struct {
	Email string `json:"email"`
}

func (a *Auth) serveLoginLinkRequest(w http.ResponseWriter, r *http.Request) {
	a.serveLinkRequest(w, r, loginLink)
}

func (a *Auth) servePasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	a.serveLinkRequest(w, r, resetLink)
}

// serveLinkRequest mails a link of kind to the active account with the
// email, if there is one, and answers 202 either way, so the answer doesn't
// tell whether the account exists.
func (a *Auth) serveLinkRequest(w http.ResponseWriter, r *http.Request, kind linkKind) {
	if !a.emailLinks() {
		writeEmailLinksOff(w)
		return
	}
	var in linkRequest
	if !readJSON(w, r, &in) {
		return
	}
	email, problem := normalizeEmail(in.Email)
	if problem != "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"email": problem}})
		return
	}
	err := a.sendLink(r.Context(), email, kind)
	if errors.Is(err, smtpmail.ErrNotConfigured) {
		// Email was switched off since the check above.
		writeEmailLinksOff(w)
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, struct{}{})
}

func writeEmailLinksOff(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, apiError{
		Error: "Email is not set up, so links can't be sent. Ask an admin for a temporary password.",
		Code:  "email_links_off",
	})
}

// sendLink stores a new token of kind for the account with email and queues
// the mail with its link, in one transaction. An unknown or disabled
// account, or one with maxOpenLinks working links, gets nothing.
func (a *Auth) sendLink(ctx context.Context, email string, kind linkKind) error {
	user, err := a.q.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read user: %w", err)
	}
	if user.DisabledAt != nil {
		return nil
	}
	token := newToken()
	content, err := a.cfg.Mail.Render(kind.template, linkMail{
		URL:     strings.TrimRight(a.cfg.PublicURL(), "/") + kind.path + "#token=" + token,
		Minutes: int(linkTTL / time.Minute),
	})
	if err != nil {
		return err
	}
	now := a.now()
	return a.inTx(ctx, func(q *store.Queries) error {
		open, err := q.CountOpenAuthTokens(ctx, store.CountOpenAuthTokensParams{UserID: user.ID, Purpose: kind.purpose, Now: now})
		if err != nil {
			return fmt.Errorf("count links: %w", err)
		}
		if open >= maxOpenLinks {
			return nil
		}
		if err := q.CreateAuthToken(ctx, store.CreateAuthTokenParams{
			TokenHash: tokenHash(token),
			UserID:    user.ID,
			Purpose:   kind.purpose,
			ExpiresAt: now.Add(linkTTL),
			CreatedAt: now,
		}); err != nil {
			return fmt.Errorf("store link: %w", err)
		}
		return a.cfg.Mail.Queue(ctx, q, user.Email, content)
	})
}

// useLink uses up token for kind and returns its user. It fails with
// errLinkInvalid when the token doesn't work.
func useLink(ctx context.Context, q *store.Queries, token string, kind linkKind, now time.Time) (store.User, error) {
	if !validToken(token) {
		return store.User{}, errLinkInvalid
	}
	id, err := q.UseAuthToken(ctx, store.UseAuthTokenParams{TokenHash: tokenHash(token), Purpose: kind.purpose, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, errLinkInvalid
	}
	if err != nil {
		return store.User{}, fmt.Errorf("use link: %w", err)
	}
	user, err := q.GetUser(ctx, id)
	if err != nil {
		return store.User{}, fmt.Errorf("read user: %w", err)
	}
	return user, nil
}

func writeLinkInvalid(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, apiError{
		Error: "This link has expired or was already used. Ask for a new one.",
		Code:  "link_invalid",
	})
}

type loginLinkUse struct {
	Token string `json:"token"`
}

// serveLoginLinkUse signs in with the token from a sign-in link. Like a
// sign-in with a password, it replaces whatever session the browser had.
func (a *Auth) serveLoginLinkUse(w http.ResponseWriter, r *http.Request) {
	var in loginLinkUse
	if !readJSON(w, r, &in) {
		return
	}
	old, err := a.currentSession(r)
	if err != nil && !errors.Is(err, errNoSession) {
		a.internalError(w, r, err)
		return
	}
	var user store.User
	var session string
	err = a.inTx(r.Context(), func(q *store.Queries) error {
		var err error
		if user, err = useLink(r.Context(), q, in.Token, loginLink, a.now()); err != nil {
			return err
		}
		if old.hash != nil {
			if err := q.DeleteSession(r.Context(), old.hash); err != nil {
				return fmt.Errorf("delete old session: %w", err)
			}
		}
		session, err = a.createSession(r.Context(), q, r, user.ID)
		return err
	})
	if errors.Is(err, errLinkInvalid) {
		writeLinkInvalid(w)
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, session)
	writeJSON(w, http.StatusOK, userAnswer{User: userFrom(user), CSRFToken: a.newCSRF(w)})
}

type passwordResetUse struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// servePasswordResetUse sets a new password with the token from a reset
// link. As with a password change, every session of the account ends and
// its open links are voided; this browser is signed in with a new session.
// The token is used up only when the new password is accepted.
func (a *Auth) servePasswordResetUse(w http.ResponseWriter, r *http.Request) {
	var in passwordResetUse
	if !readJSON(w, r, &in) {
		return
	}
	if !validToken(in.Token) {
		writeLinkInvalid(w)
		return
	}
	if msg := checkPassword(in.Password); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"password": msg}})
		return
	}
	hash, err := a.hash(r.Context(), in.Password)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	var user store.User
	var session string
	err = a.inTx(r.Context(), func(q *store.Queries) error {
		var err error
		if user, err = useLink(r.Context(), q, in.Token, resetLink, a.now()); err != nil {
			return err
		}
		if err := q.SetUserPassword(r.Context(), store.SetUserPasswordParams{ID: user.ID, PasswordHash: hash}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if err := endAccess(r.Context(), q, user.ID); err != nil {
			return err
		}
		session, err = a.createSession(r.Context(), q, r, user.ID)
		return err
	})
	if errors.Is(err, errLinkInvalid) {
		writeLinkInvalid(w)
		return
	}
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	a.setSessionCookie(w, session)
	writeJSON(w, http.StatusOK, userAnswer{User: userFrom(user), CSRFToken: a.newCSRF(w)})
}

// PruneAuthTokens deletes expired links. The prune_auth_tokens housekeeping
// job runs it.
func (a *Auth) PruneAuthTokens(ctx context.Context) error {
	n, err := a.q.PruneAuthTokens(ctx, a.now())
	if err != nil {
		return fmt.Errorf("prune auth tokens: %w", err)
	}
	if n > 0 {
		a.log.InfoContext(ctx, "pruned expired links", "rows", n)
	}
	return nil
}
