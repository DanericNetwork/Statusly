package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// Service serves the config file routes.
type Service struct {
	deps Deps
	log  *slog.Logger
	now  func() time.Time
}

// New returns the service.
func New(d Deps, logger *slog.Logger) *Service {
	return &Service{deps: d, log: logger, now: time.Now}
}

// AdminRoutes returns the /api/admin/config routes. Admins only.
//
// GET …/export downloads the file. POST …/import/preview takes a file as
// the body and answers the Report of importing it, without importing it;
// POST …/import imports it. A file with problems answers 422 with the JSON
// path of each in fields.
func (s *Service) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	admin := func(h func(http.ResponseWriter, *http.Request)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(h)).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/config/export":          admin(s.serveExport),
		"POST /api/admin/config/import/preview": admin(func(w http.ResponseWriter, r *http.Request) { s.serveImport(w, r, false) }),
		"POST /api/admin/config/import":         admin(func(w http.ResponseWriter, r *http.Request) { s.serveImport(w, r, true) }),
	}
}

type apiError struct {
	Error    string            `json:"error"`
	Code     string            `json:"code,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	Warnings []Warning         `json:"warnings,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "config file request failed", "path", r.URL.Path, "error", err)
	writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong."})
}

func (s *Service) serveExport(w http.ResponseWriter, r *http.Request) {
	doc, err := Export(r.Context(), s.deps)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out, err := Encode(doc)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+FileName(s.now())+`"`)
	_, _ = w.Write(out)
}

func (s *Service) serveImport(w http.ResponseWriter, r *http.Request, apply bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxSize))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "The file is too large.", Code: "too_large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: "The file couldn't be read."})
		return
	}
	doc, err := Parse(raw)
	if err == nil {
		var report Report
		report, err = Import(r.Context(), s.deps, doc, apply)
		if err == nil {
			if apply {
				s.log.InfoContext(r.Context(), "config imported", "counts", report.Counts)
			}
			writeJSON(w, http.StatusOK, report)
			return
		}
	}
	if invalid, ok := errors.AsType[*InvalidError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{
			Error: "The file has problems.", Code: "invalid_config", Fields: invalid.Fields, Warnings: invalid.Warnings,
		})
		return
	}
	s.internalError(w, r, err)
}

// Encode writes a document as a file: indented, with a newline at the end,
// and <, > and & as they are, so the file reads well in a diff.
func Encode(doc Document) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// FileName names an export made at t.
func FileName(t time.Time) string {
	return "statusly-config-" + t.Format("2006-01-02") + ".json"
}
