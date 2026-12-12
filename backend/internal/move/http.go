package move

import (
	"encoding/json"
	"errors"
	"net/http"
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
var allowedPrefixes = []string{"/api/admin/transfer/", "/api/setup/", "/api/transfer/"}

// Gate refuses writes while the instance moves, with 503 and code
// "moving". Reads pass, so the web app and public status pages keep
// working; the agent API is refused entirely (see agentPrefix).
func (m *Mode) Gate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.Moving() || !refused(r) {
			h.ServeHTTP(w, r)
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
	// MovedTo is the new server's URL once a direct transfer finished.
	MovedTo string `json:"moved_to,omitempty"`
}

func (m *Mode) state() State {
	since, ok := m.Since()
	if !ok {
		return State{}
	}
	return State{Moving: true, Since: &since, MovedTo: m.MovedTo()}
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
		"POST /api/admin/transfer/move":   admin(m.serveStart),
		"DELETE /api/admin/transfer/move": admin(m.serveCancel),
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
