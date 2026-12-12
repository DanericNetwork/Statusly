package transfer

import (
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// Service serves the admin's transfer page.
type Service struct {
	pool      *pgxpool.Pool
	src       Source
	publicURL func() string
	log       *slog.Logger
	now       func() time.Time
	// running is set while an export runs, downloaded or scheduled.
	running atomic.Bool
	// sched is set by UseSchedule.
	sched *Schedule
}

// New returns the service. publicURL names the downloaded file.
func New(pool *pgxpool.Pool, src Source, publicURL func() string, logger *slog.Logger) *Service {
	return &Service{pool: pool, src: src, publicURL: publicURL, log: logger, now: time.Now}
}

// AdminRoutes returns the /api/admin/transfer routes. Admins only.
//
// The export is a plain HTML form post (fields passphrase, history and
// csrf_token), so the browser saves the answer to disk as it streams in.
//
// With UseSchedule, the /api/admin/transfer/scheduled routes too.
func (s *Service) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	routes := map[string]http.Handler{
		"POST /api/admin/transfer/export": a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			a.RequireFormCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				s.serveExport(w, r, u)
			})).ServeHTTP(w, r)
		}),
	}
	if s.sched != nil {
		maps.Copy(routes, s.scheduleRoutes(a))
	}
	return routes
}

type apiError struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(e)
}

func (s *Service) serveExport(w http.ResponseWriter, r *http.Request, u auth.User) {
	opts := ExportOptions{
		Passphrase: r.PostFormValue("passphrase"),
		History:    formBool(r.PostFormValue("history")),
	}
	if len([]rune(opts.Passphrase)) < MinPassphrase {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error:  "Check the passphrase.",
			Fields: map[string]string{"passphrase": ErrPassphrase.Error()},
		})
		return
	}
	// One at a time: each export holds a connection and a snapshot open
	// for as long as it runs.
	if !s.running.CompareAndSwap(false, true) {
		writeError(w, http.StatusConflict, apiError{Error: "An export is already running. Try again when it is done.", Code: "export_running"})
		return
	}
	defer s.running.Store(false)

	// A big export takes longer than any write deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	name := fileName(s.publicURL(), time.Now())
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	start := time.Now()
	sw := &startedWriter{w: w}
	m, err := Export(r.Context(), s.pool, s.src, opts, sw)
	if err != nil {
		if !sw.started {
			s.log.ErrorContext(r.Context(), "export failed", "error", err)
			w.Header().Del("Content-Disposition")
			writeError(w, http.StatusInternalServerError, apiError{Error: "The export failed: " + err.Error()})
			return
		}
		// Half a file is already out: break the connection, so the
		// browser marks the download as failed.
		s.log.ErrorContext(r.Context(), "export failed while streaming", "error", err)
		panic(http.ErrAbortHandler)
	}
	s.log.InfoContext(r.Context(), "export downloaded", "user_id", u.ID, "history", m.History, "final", m.Final,
		"tables", len(m.Tables), "duration", time.Since(start).Round(time.Millisecond))
}

// startedWriter records whether anything was written yet.
type startedWriter struct {
	w       http.ResponseWriter
	started bool
}

func (s *startedWriter) Write(b []byte) (int, error) {
	s.started = true
	return s.w.Write(b)
}

func formBool(v string) bool {
	switch v {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9.-]+`)

// fileName names an export after the instance's host and the time, such as
// statusly-status.example.com-20261212-1030.statusly.
func fileName(publicURL string, now time.Time) string {
	host := ""
	if u, err := url.Parse(publicURL); err == nil {
		host = strings.Trim(unsafeName.ReplaceAllString(u.Hostname(), "-"), "-.")
	}
	stamp := now.UTC().Format("20060102-1504")
	if host == "" {
		return "statusly-" + stamp + Extension
	}
	return "statusly-" + host + "-" + stamp + Extension
}
