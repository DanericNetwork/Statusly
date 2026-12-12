package kuma

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
)

// MaxSize bounds an upload. A kuma.db holds the history as well, so it may
// be large; it is streamed to a temporary file, never held in memory.
const MaxSize = 2 << 30

// Service serves the Uptime Kuma import routes.
type Service struct {
	deps configdoc.Deps
	log  *slog.Logger
	now  func() time.Time
	// TempDir is where an upload is kept while it is read; "" is the
	// system's.
	TempDir string
}

// New returns the service. The import writes through deps, as the config
// file import does.
func New(d configdoc.Deps, logger *slog.Logger) *Service {
	return &Service{deps: d, log: logger, now: time.Now}
}

// Report is what an import did, or would do: the config import's report
// for the converted file, and what the conversion left out or changed.
type Report struct {
	configdoc.Report
	Source  Source    `json:"source"`
	Skipped []Skipped `json:"skipped"`
	Notes   []Note    `json:"notes"`
	// Push are the push monitors, which get new URLs to call. A preview
	// can't show the URLs yet, as the tokens are made by the import.
	Push []PushURL `json:"push"`
}

// PushURL is a push monitor and the URL to call, "" in a preview.
type PushURL struct {
	Ref  string `json:"ref"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// AdminRoutes returns the /api/admin/kuma routes. Admins only.
//
// POST …/import/preview takes a Kuma file as the body and answers the
// Report of importing it, without importing it; POST …/import imports it.
// The query's docker_agent names the agent for Docker monitors. A file
// with problems answers 422, with each problem under the name of the Kuma
// object it is in.
func (s *Service) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	admin := func(h func(http.ResponseWriter, *http.Request)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(h)).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"POST /api/admin/kuma/import/preview": admin(func(w http.ResponseWriter, r *http.Request) { s.serveImport(w, r, false) }),
		"POST /api/admin/kuma/import":         admin(func(w http.ResponseWriter, r *http.Request) { s.serveImport(w, r, true) }),
	}
}

type apiError struct {
	Error    string              `json:"error"`
	Code     string              `json:"code,omitempty"`
	Fields   map[string]string   `json:"fields,omitempty"`
	Warnings []configdoc.Warning `json:"warnings,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) serveImport(w http.ResponseWriter, r *http.Request, apply bool) {
	path, err := s.save(w, r)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "The file is too large.", Code: "too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: "The file couldn't be read."})
		return
	}
	defer func() { _ = os.Remove(path) }()

	src, err := ReadFile(r.Context(), path)
	switch {
	case errors.Is(err, ErrMariaDB):
		writeJSON(w, http.StatusUnprocessableEntity, apiError{
			Error: "This Uptime Kuma keeps its data in MariaDB. Pick a JSON backup or a SQLite copy of it instead.",
			Code:  "kuma_mariadb",
		})
		return
	case errors.Is(err, ErrNotKuma):
		writeJSON(w, http.StatusUnprocessableEntity, apiError{
			Error: "This isn't an Uptime Kuma backup or kuma.db.", Code: "not_kuma",
		})
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}

	opts := Options{DockerAgent: strings.TrimSpace(r.URL.Query().Get("docker_agent")), Today: s.now()}
	report, err := s.Import(r.Context(), src, opts, apply)
	if invalid, ok := errors.AsType[*InvalidError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{
			Error: "Some objects can't be imported.", Code: "invalid_config", Fields: invalid.Fields, Warnings: invalid.Warnings,
		})
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if apply {
		s.log.InfoContext(r.Context(), "uptime kuma imported", "format", src.Format, "version", src.Version,
			"counts", report.Counts, "skipped", len(report.Skipped))
	}
	writeJSON(w, http.StatusOK, report)
}

// save streams the body to a temporary file and returns its path.
func (s *Service) save(w http.ResponseWriter, r *http.Request) (string, error) {
	f, err := os.CreateTemp(s.TempDir, "kuma-import-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, MaxSize))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "uptime kuma import failed", "path", r.URL.Path, "error", err)
	writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong."})
}

// InvalidError is a converted file the config import refused, with each
// problem under the name of the Kuma object it is in, such as
// `Monitor “API” · config.url`.
type InvalidError struct {
	Fields   map[string]string
	Warnings []configdoc.Warning
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("kuma: %d problems", len(e.Fields))
}

// maxAttempts bounds the imports tried while leaving refused objects out.
// One attempt finds every problem of the file, so a second one normally
// goes through.
const maxAttempts = 5

// Import converts src and imports it, or with apply false previews it. An
// object Statusly refuses, such as a monitor with a URL it can't check, is
// left out and listed as skipped, and the rest is imported: the admin can't
// fix a Kuma file the way they can fix a config file.
func (s *Service) Import(ctx context.Context, src Source, opts Options, apply bool) (Report, error) {
	if opts.Unavailable == nil {
		opts.Unavailable = s.deps.Channels.Unavailable
	}
	res := Convert(src, opts)
	var report configdoc.Report
	for attempt := 1; ; attempt++ {
		var err error
		report, err = configdoc.Import(ctx, s.deps, res.Doc, apply)
		invalid, ok := errors.AsType[*configdoc.InvalidError](err)
		if !ok {
			if err != nil {
				return Report{}, err
			}
			break
		}
		objects, solvable := refused(res.Doc, invalid.Fields)
		if !solvable || attempt == maxAttempts {
			out := &InvalidError{Fields: map[string]string{}}
			for path, msg := range invalid.Fields {
				out.Fields[label(res.Doc, path)] = msg
			}
			for _, wn := range invalid.Warnings {
				out.Warnings = append(out.Warnings, configdoc.Warning{At: label(res.Doc, wn.At), Message: wn.Message})
			}
			return Report{}, out
		}
		res.leaveOut(objects)
	}
	for i, wn := range report.Warnings {
		report.Warnings[i].At = label(res.Doc, wn.At)
	}
	for i, sec := range report.Secrets {
		report.Secrets[i].At = label(res.Doc, sec.At)
	}

	out := Report{Report: report, Source: src, Skipped: res.Skipped, Notes: res.Notes, Push: []PushURL{}}
	ids := map[string]int64{}
	for _, item := range report.Items {
		if item.Kind == configdoc.KindMonitor {
			ids[item.Ref] = item.ID
		}
	}
	for _, ref := range res.Push {
		p := PushURL{Ref: ref, Name: nameOf(res.Doc, ref)}
		if id := ids[ref]; apply && id != 0 {
			u, err := s.deps.Monitors.PushURL(ctx, id)
			if err != nil {
				return Report{}, err
			}
			p.URL = u
		}
		out.Push = append(out.Push, p)
	}
	return out, nil
}

func nameOf(doc configdoc.Document, ref string) string {
	for _, m := range doc.Monitors {
		if m.Ref == ref {
			return m.Name
		}
	}
	return ref
}
