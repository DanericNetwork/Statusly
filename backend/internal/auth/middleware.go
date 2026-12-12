package auth

import (
	"crypto/subtle"
	"errors"
	"net/http"
)

// CSRFHeader carries the CSRF token on every write.
const CSRFHeader = "X-CSRF-Token"

// RequireUser calls h with the signed-in user, or answers 401.
func (a *Auth) RequireUser(h func(http.ResponseWriter, *http.Request, User)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := a.mustSession(w, r)
		if !ok {
			return
		}
		h(w, r, s.user)
	})
}

// RequireAdmin is RequireUser for admins only: members get 403.
func (a *Auth) RequireAdmin(h func(http.ResponseWriter, *http.Request, User)) http.Handler {
	return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u User) {
		if !u.IsAdmin() {
			writeError(w, http.StatusForbidden, apiError{Error: "Only admins can do this.", Code: "admin_only"})
			return
		}
		h(w, r, u)
	})
}

// RequireCSRF lets GET and HEAD through and checks every other method: the
// X-CSRF-Token header must match the CSRF cookie. A failure answers 403
// with code csrf_invalid, so the web app can fetch a new token and retry.
func (a *Auth) RequireCSRF(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			h.ServeHTTP(w, r)
			return
		}
		if !a.validCSRF(r) {
			writeError(w, http.StatusForbidden, apiError{Error: "The CSRF token is missing or invalid.", Code: "csrf_invalid"})
			return
		}
		h.ServeHTTP(w, r)
	})
}

// CSRFField is the form field that carries the CSRF token when a plain HTML
// form posts, for a download the browser saves itself.
const CSRFField = "csrf_token"

// maxFormBody bounds the body of a plain HTML form post.
const maxFormBody = 16 << 10

// RequireFormCSRF is RequireCSRF for a plain HTML form post: the token comes
// in the csrf_token form field (or the header) instead. A browser streams
// the answer of such a post to disk, which a fetch can't do.
func (a *Auth) RequireFormCSRF(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
		sent := r.Header.Get(CSRFHeader)
		if sent == "" {
			sent = r.PostFormValue(CSRFField)
		}
		if !a.sameCSRF(r, sent) {
			writeError(w, http.StatusForbidden, apiError{Error: "The CSRF token is missing or invalid.", Code: "csrf_invalid"})
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (a *Auth) validCSRF(r *http.Request) bool {
	return a.sameCSRF(r, r.Header.Get(CSRFHeader))
}

// sameCSRF reports whether sent matches the CSRF cookie.
func (a *Auth) sameCSRF(r *http.Request, sent string) bool {
	c, err := r.Cookie(a.csrfCookieName())
	if err != nil || !validToken(c.Value) {
		return false
	}
	return sent != "" && subtle.ConstantTimeCompare([]byte(sent), []byte(c.Value)) == 1
}

// mustSession returns the request's session, or answers 401 (or 500) and
// returns false.
func (a *Auth) mustSession(w http.ResponseWriter, r *http.Request) (session, bool) {
	s, err := a.currentSession(r)
	switch {
	case errors.Is(err, errNoSession):
		writeError(w, http.StatusUnauthorized, apiError{Error: "You are not signed in.", Code: "unauthenticated"})
		return session{}, false
	case err != nil:
		a.internalError(w, r, err)
		return session{}, false
	}
	return s, true
}
