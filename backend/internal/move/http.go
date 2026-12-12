package move

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// agentPrefix is where the agent API lives (agentapi). The agent API
// answers 503 during a move even to reads: a config poll that worked would
// count as contact with the master, and agents would never switch to their
// local alerts while the master's outbox is paused.
const agentPrefix = "/api/agent/"

// retryAfter is the Retry-After of a refused request, in seconds.
const retryAfter = "60"

// allowed are the writes that still work during a move: signing in and out,
// so an admin can reach the transfer page, and the transfer page itself
// (the final export, and cancelling the move).
var allowed = map[string]bool{
	"POST /api/auth/login":          true,
	"POST /api/auth/login-link/use": true,
	"POST /api/auth/logout":         true,
}

// allowedPrefixes are path prefixes whose writes still work during a move.
// Setup routes only answer before setup is done, when nothing can move.
// /api/transfer/ is the new server's side of a direct transfer, which runs
// in move mode.
// /api/instance/ answers the identity challenge, which the old master's
// own check of the new URL never needs, but which costs nothing.
var allowedPrefixes = []string{"/api/admin/transfer/", "/api/setup/", "/api/transfer/", "/api/instance/"}

// Follow is what announcing a new URL needs from the rest of the backend.
type Follow struct {
	// Check asks the server at url to prove it is this instance, with
	// this instance's key.
	Check func(ctx context.Context, url string) error
	// Agents answers an agent's call once the new URL is announced: it
	// tells the agent where to go, signed with the instance key.
	Agents func(w http.ResponseWriter, r *http.Request, url string)
	// PublicURL is this server's own URL, which is never the new one.
	PublicURL func() string
}

// UseFollow turns announcing on. Call it before serving.
func (m *Mode) UseFollow(f Follow) { m.follow = &f }

// Gate refuses writes while the instance moves, with 503 and code
// "moving". Reads pass, so the web app and public status pages keep
// working; the agent API is refused entirely (see agentPrefix).
func (m *Mode) Gate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.Moving() || !refused(r) {
			h.ServeHTTP(w, r)
			return
		}
		if to, _, ok := m.Announced(); ok && m.follow != nil && strings.HasPrefix(r.URL.Path, agentPrefix) {
			m.follow.Agents(w, r, to)
			return
		}
		w.Header().Set("Retry-After", retryAfter)
		writeJSON(w, http.StatusServiceUnavailable, apiError{
			Error: "This server is moving to a new one, so it takes no changes now. Try again on the new server.",
			Code:  Code,
		})
	})
}

// refused reports whether r is refused during a move.
func refused(r *http.Request) bool {
	path := r.URL.Path
	if strings.HasPrefix(path, agentPrefix) {
		return true
	}
	if !strings.HasPrefix(path, "/api/") {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if allowed[r.Method+" "+path] {
		return false
	}
	for _, p := range allowedPrefixes {
		if strings.HasPrefix(path, p) {
			return false
		}
	}
	return true
}

// State is the answer of the move routes.
type State struct {
	Moving bool       `json:"moving"`
	Since  *time.Time `json:"since,omitempty"`
	// MovedTo is the new server's URL once a direct transfer finished,
	// or once the admin announced it.
	MovedTo string `json:"moved_to,omitempty"`
	// AnnouncedAt is when agents started being told to follow MovedTo.
	AnnouncedAt *time.Time `json:"announced_at,omitempty"`
	// SameURL is set when MovedTo is this server's own URL: the move kept
	// the domain, so only the DNS has to change, and agents reconnect by
	// themselves.
	SameURL bool `json:"same_url,omitempty"`
}

func (m *Mode) state() State {
	since, ok := m.Since()
	if !ok {
		return State{}
	}
	st := State{Moving: true, Since: &since, MovedTo: m.MovedTo()}
	st.SameURL = st.MovedTo != "" && m.follow != nil && SameURL(st.MovedTo, m.follow.PublicURL())
	if _, at, ok := m.Announced(); ok {
		st.AnnouncedAt = &at
	}
	return st
}

// Routes returns the move routes: GET /api/move for every signed-in user
// (the web app shows a banner and makes forms read-only), and the admin
// actions on /api/admin/transfer/move: POST starts a move, DELETE cancels
// it.
func (m *Mode) Routes(a *auth.Auth) map[string]http.Handler {
	admin := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/move": a.RequireUser(func(w http.ResponseWriter, _ *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, m.state())
		}),
		"POST /api/admin/transfer/move":     admin(m.serveStart),
		"DELETE /api/admin/transfer/move":   admin(m.serveCancel),
		"POST /api/admin/transfer/announce": admin(m.serveAnnounce),
	}
}

func (m *Mode) serveStart(w http.ResponseWriter, r *http.Request, u auth.User) {
	since, err := m.Start(r.Context())
	switch {
	case errors.Is(err, ErrAlreadyMoving):
		writeJSON(w, http.StatusConflict, apiError{Error: "The move has already started.", Code: "already_moving"})
		return
	case err != nil:
		m.log.ErrorContext(r.Context(), "starting the move failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
		return
	}
	m.log.WarnContext(r.Context(), "move started: writes, checks and sending are paused", "user_id", u.ID, "moving_since", since)
	writeJSON(w, http.StatusOK, m.state())
}

func (m *Mode) serveCancel(w http.ResponseWriter, r *http.Request, u auth.User) {
	err := m.Cancel(r.Context())
	switch {
	case errors.Is(err, ErrNotMoving):
		writeJSON(w, http.StatusConflict, apiError{Error: "No move is under way.", Code: "not_moving"})
		return
	case err != nil:
		m.log.ErrorContext(r.Context(), "cancelling the move failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
		return
	}
	m.log.InfoContext(r.Context(), "move cancelled: writes, checks and sending resume", "user_id", u.ID)
	writeJSON(w, http.StatusOK, m.state())
}

// serveAnnounce checks that the URL in the body is this instance, then
// tells agents to follow it.
func (m *Mode) serveAnnounce(w http.ResponseWriter, r *http.Request, u auth.User) {
	if m.follow == nil {
		writeJSON(w, http.StatusNotFound, apiError{Error: "Not found."})
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "Send the new server's URL as JSON.", Code: "invalid_json"})
		return
	}
	to, ok := NormalizeURL(in.URL)
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "Enter the new server's URL, such as https://status.example.com.", Code: "url"})
		return
	}
	if SameURL(to, m.follow.PublicURL()) {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "That is this server's own URL. Agents reconnect by themselves when only the DNS changes.", Code: "same_url"})
		return
	}
	if !m.Moving() {
		writeJSON(w, http.StatusConflict, apiError{Error: "No move is under way.", Code: "not_moving"})
		return
	}
	if err := m.follow.Check(r.Context(), to); err != nil {
		m.log.WarnContext(r.Context(), "the new server failed the identity check", "url", to, "error", err)
		writeJSON(w, http.StatusUnprocessableEntity, apiError{
			Error: "The server at that URL did not prove it is this instance: " + err.Error() + ". Restore the export there first, and check the URL.",
			Code:  "identity",
		})
		return
	}
	_, err := m.Announce(r.Context(), to)
	switch {
	case errors.Is(err, ErrNotMoving):
		writeJSON(w, http.StatusConflict, apiError{Error: "No move is under way.", Code: "not_moving"})
		return
	case err != nil:
		m.log.ErrorContext(r.Context(), "announcing the new URL failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
		return
	}
	m.log.WarnContext(r.Context(), "new URL announced: agents are told to follow it", "user_id", u.ID, "url", to)
	writeJSON(w, http.StatusOK, m.state())
}

// NormalizeURL checks a server URL (http or https, a host, no query,
// fragment or user info) and drops a trailing slash.
func NormalizeURL(raw string) (string, bool) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	return raw, true
}

// SameURL reports whether a and b are the same server URL, ignoring case
// and a trailing slash. An empty or invalid URL is never the same.
func SameURL(a, b string) bool {
	na, ok := NormalizeURL(a)
	if !ok {
		return false
	}
	nb, ok := NormalizeURL(b)
	return ok && strings.EqualFold(na, nb)
}

// apiError is the API's error format (see internal/server).
type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
