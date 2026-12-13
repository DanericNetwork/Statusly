package display

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// maxBody bounds a JSON request body. Contents at their limits fit well
// within it.
const maxBody = 256 << 10

// Routes returns the /api/displays routes, admins only with CSRF on
// writes, and the screens' routes, which need no session.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	admin := func(h http.HandlerFunc) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(h).ServeHTTP(w, r)
		})
	}
	routes := map[string]http.Handler{
		"GET /api/displays":                        admin(s.serveList),
		"POST /api/displays":                       admin(s.serveCreate),
		"GET /api/displays/{id}":                   admin(s.serveGet),
		"PATCH /api/displays/{id}":                 admin(s.serveUpdate),
		"DELETE /api/displays/{id}":                admin(s.serveDelete),
		"PUT /api/displays/{id}/contents":          admin(s.serveContents),
		"GET /api/displays/{id}/tokens":            admin(s.serveTokens),
		"POST /api/displays/{id}/tokens":           admin(s.serveCreateToken),
		"DELETE /api/displays/{id}/tokens/{token}": admin(s.serveRevokeToken),
	}
	for pattern, h := range s.rotationRoutes(admin) {
		routes[pattern] = h
	}
	for pattern, h := range s.screenRoutes() {
		routes[pattern] = h
	}
	return routes
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.q.ListDisplays(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list displays: %w", err))
		return
	}
	displays := make([]Display, len(rows))
	for i, row := range rows {
		displays[i] = displayFrom(row)
	}
	writeJSON(w, http.StatusOK, map[string][]Display{"displays": displays})
}

// serveCreate stores a new display. slug and name are required; the rest
// has defaults.
func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := defaults()
	v.apply(in)
	row, err := s.create(r.Context(), v)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]Display{"display": displayFrom(row)})
}

// serveGet answers with a display and its contents.
func (s *Service) serveGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetDisplay(r.Context(), id)
	if err != nil {
		s.writeFailure(w, r, notFound(err))
		return
	}
	contents, err := readContents(r.Context(), s.q, id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read contents: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"display": displayFrom(row), "groups": contents.Groups, "servers": contents.Servers,
	})
}

// serveUpdate changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	if in.empty() {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send at least one field to change."})
		return
	}
	row, err := s.update(r.Context(), id, in)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]Display{"display": displayFrom(row)})
}

func (s *Service) serveDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.writeFailure(w, r, s.remove(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveContents replaces a display's contents with the groups and servers
// sent.
func (s *Service) serveContents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in contentsInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.Groups == nil || in.Servers == nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send the groups and the servers, or an empty list for none."})
		return
	}
	contents, err := s.replaceContents(r.Context(), id, *in.Groups, *in.Servers)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, contents)
}

// apiError is the API error format: {"error": "message"}, plus "fields" for
// validation errors per field, as the other areas answer.
type apiError struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	writeJSON(w, status, e)
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "display request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}

// readJSON decodes the body into v, or answers 400 and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(v); err != nil {
		msg := "The request body is not valid JSON."
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			msg = "The request body is too large."
		}
		writeError(w, http.StatusBadRequest, apiError{Error: msg})
		return false
	}
	return true
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This display doesn't exist."})
}

// notFound turns "no rows" into errNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}

// writeFailure answers for err and reports whether there was one.
func (s *Service) writeFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	switch inv, invalid := errors.AsType[*invalidError](err); {
	case invalid:
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: inv.fields})
	case errors.Is(err, errNotFound):
		writeNotFound(w)
	default:
		s.internalError(w, r, err)
	}
	return true
}

// pathID reads the {id} path value, or answers 404 and returns false.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeNotFound(w)
		return 0, false
	}
	return id, true
}
