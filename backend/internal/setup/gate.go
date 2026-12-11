package setup

import (
	"net/http"
	"path"
	"strings"
)

// openPaths stay reachable while setup runs: the probes, the wizard's own
// routes (its test buttons included) and the auth routes the wizard's page
// needs once the first admin is signed in.
var openPaths = map[string]bool{
	"/healthz":         true,
	"/readyz":          true,
	"/api/setup":       true,
	"/api/auth/csrf":   true,
	"/api/auth/me":     true,
	"/api/auth/logout": true,
}

func open(p string) bool {
	// ServeMux routes the cleaned path, so the gate decides on it too.
	p = path.Clean("/" + p)
	return openPaths[p] || strings.HasPrefix(p, "/api/setup/")
}

// Gate keeps every route outside the allow-list closed until setup is
// finished: browsers (Accept: text/html) are sent to /setup, everything
// else gets 503 with the wizard's address.
func (s *Setup) Gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.done.Load() || open(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		done, err := s.Completed(r.Context())
		if err != nil {
			s.log.ErrorContext(r.Context(), "setup gate can't read the setup state", "error", err)
			writeError(w, http.StatusServiceUnavailable, apiError{Error: "The database can't be reached. Try again."})
			return
		}
		if done {
			next.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/setup", http.StatusFound)
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error":     "setup is not finished",
			"setup_url": "/setup",
		})
	})
}
