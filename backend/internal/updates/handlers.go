package updates

import (
	"encoding/json"
	"net/http"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// AdminRoutes returns the /api/admin/updates routes. Admins only.
//
// GET answers the Status, asking GitHub first when the kept answer is
// stale. POST …/check asks GitHub now (at most every forceEvery) and
// answers the Status too.
func (s *Service) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	admin := func(force bool) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.serveStatus(w, r, force) })
			if force {
				a.RequireCSRF(h).ServeHTTP(w, r)
				return
			}
			h.ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/updates":        admin(false),
		"POST /api/admin/updates/check": admin(true),
	}
}

func (s *Service) serveStatus(w http.ResponseWriter, r *http.Request, force bool) {
	st, err := s.Status(r.Context(), force)
	if err != nil {
		s.log.ErrorContext(r.Context(), "updates request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong. Try again."})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
