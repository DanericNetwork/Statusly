package server

import (
	"context"
	"net/http"
	"time"
)

// readyTimeout keeps /readyz fast when a dependency hangs instead of failing.
const readyTimeout = 2 * time.Second

// serveHealthz answers 200 whenever the process can serve HTTP. It checks
// nothing else on purpose: the container health check uses it, and a Postgres
// hiccup must not make Docker restart a healthy backend.
func (s *Server) serveHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.cfg.Version})
}

// serveReadyz answers 503 while a dependency (Postgres) can't be reached.
func (s *Server) serveReadyz(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Ready != nil {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := s.cfg.Ready(ctx); err != nil {
			s.log.WarnContext(r.Context(), "not ready", "error", err)
			writeError(w, http.StatusServiceUnavailable, apiError{Error: "not ready"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
