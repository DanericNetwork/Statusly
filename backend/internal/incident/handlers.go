package incident

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// Routes returns the /api/incidents routes, signed in with CSRF on writes.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/incidents":                            member(s.serveList),
		"POST /api/incidents":                           member(s.serveCreate),
		"GET /api/incidents/{id}":                       member(s.serveGet),
		"PATCH /api/incidents/{id}":                     member(s.serveUpdate),
		"DELETE /api/incidents/{id}":                    member(s.serveDelete),
		"POST /api/incidents/{id}/updates":              member(s.serveAddUpdate),
		"PATCH /api/incidents/{id}/updates/{updateId}":  member(s.serveEditUpdate),
		"DELETE /api/incidents/{id}/updates/{updateId}": member(s.serveDeleteUpdate),
	}
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request, _ auth.User) {
	incidents, err := s.list(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]Incident{"incidents": incidents})
}

// serveCreate opens an incident; its message is the first update.
func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	d, err := s.create(r.Context(), u.ID, in)
	s.writeDetail(w, r, http.StatusCreated, d, err)
}

func (s *Service) serveGet(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	d, err := s.get(r.Context(), id)
	s.writeDetail(w, r, http.StatusOK, d, err)
}

// serveUpdate changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	if in == (input{}) {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send at least one field to change."})
		return
	}
	d, err := s.update(r.Context(), id, in)
	s.writeDetail(w, r, http.StatusOK, d, err)
}

func (s *Service) serveDelete(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if s.writeFailure(w, r, s.remove(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveAddUpdate posts an update and answers with the whole incident, as
// its status may have changed with it.
func (s *Service) serveAddUpdate(w http.ResponseWriter, r *http.Request, u auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in updateInput
	if !readJSON(w, r, &in) {
		return
	}
	d, err := s.addUpdate(r.Context(), id, u.ID, in)
	s.writeDetail(w, r, http.StatusCreated, d, err)
}

func (s *Service) serveEditUpdate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	updateID, ok := pathID(w, r, "updateId")
	if !ok {
		return
	}
	var in updateInput
	if !readJSON(w, r, &in) {
		return
	}
	if in == (updateInput{}) {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send at least one field to change."})
		return
	}
	d, err := s.editUpdate(r.Context(), id, updateID, in)
	s.writeDetail(w, r, http.StatusOK, d, err)
}

func (s *Service) serveDeleteUpdate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	updateID, ok := pathID(w, r, "updateId")
	if !ok {
		return
	}
	d, err := s.deleteUpdate(r.Context(), id, updateID)
	s.writeDetail(w, r, http.StatusOK, d, err)
}

// writeDetail answers with one incident, or for err.
func (s *Service) writeDetail(w http.ResponseWriter, r *http.Request, status int, d Detail, err error) {
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, status, map[string]Detail{"incident": d})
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
	case errors.Is(err, errUpdateNotFound):
		writeError(w, http.StatusNotFound, apiError{Error: "This update doesn't exist."})
	case errors.Is(err, errLastUpdate):
		writeError(w, http.StatusConflict, apiError{
			Error: "An incident needs at least one update. Delete the incident instead.", Code: "last_update",
		})
	default:
		s.internalError(w, r, err)
	}
	return true
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This incident doesn't exist."})
}

// pathID reads a path value as an id, or answers 404 and returns false.
func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeNotFound(w)
		return 0, false
	}
	return id, true
}
