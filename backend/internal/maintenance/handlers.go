package maintenance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// Routes returns the /api/maintenance routes, signed in with CSRF on
// writes.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/maintenance":               member(s.serveList),
		"POST /api/maintenance":              member(s.serveCreate),
		"GET /api/maintenance/{id}":          member(s.serveGet),
		"PATCH /api/maintenance/{id}":        member(s.serveUpdate),
		"DELETE /api/maintenance/{id}":       member(s.serveDelete),
		"POST /api/maintenance/{id}/end-now": member(s.serveEndNow),
	}
}

// Location is a place monitors run from, for the agent picker: "master"
// (this backend) or an agent's id, with how many monitors run there.
type Location struct {
	Location string `json:"location"`
	Monitors int64  `json:"monitors"`
}

// serveList answers every window, by title, with the locations monitors
// run from.
func (s *Service) serveList(w http.ResponseWriter, r *http.Request, _ auth.User) {
	ctx := r.Context()
	rows, err := s.q.ListMaintenanceWindows(ctx)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list windows: %w", err))
		return
	}
	all, err := s.q.ListMaintenanceTargets(ctx)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list targets: %w", err))
		return
	}
	targets := map[int64][]target{}
	for _, t := range all {
		targets[t.WindowID] = append(targets[t.WindowID], target{monitorID: t.MonitorID, location: t.Location})
	}
	counts, err := s.q.ListLocationMonitorCounts(ctx)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list locations: %w", err))
		return
	}
	now := s.now()
	windows := make([]Window, len(rows))
	for i, row := range rows {
		windows[i] = windowFrom(row, targets[row.ID], now)
	}
	locations := make([]Location, len(counts))
	for i, c := range counts {
		locations[i] = Location(c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"windows": windows, "locations": locations})
}

func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := s.defaults()
	v.apply(in)
	row, err := s.create(r.Context(), v)
	if s.writeFailure(w, r, err) {
		return
	}
	s.applyNow(r.Context())
	s.writeWindow(w, r, http.StatusCreated, row.ID)
}

func (s *Service) serveGet(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.writeWindow(w, r, http.StatusOK, id)
}

// serveUpdate changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdate(w http.ResponseWriter, r *http.Request, _ auth.User) {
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
	if _, err := s.update(r.Context(), id, in); s.writeFailure(w, r, err) {
		return
	}
	s.applyNow(r.Context())
	s.writeWindow(w, r, http.StatusOK, id)
}

func (s *Service) serveDelete(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.writeFailure(w, r, s.remove(r.Context(), id)) {
		return
	}
	s.applyNow(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// serveEndNow ends the occurrence in effect, and its monitors leave
// maintenance before the answer.
func (s *Service) serveEndNow(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := s.endNow(r.Context(), id); s.writeFailure(w, r, err) {
		return
	}
	s.applyNow(r.Context())
	s.writeWindow(w, r, http.StatusOK, id)
}

// applyNow applies the windows right after a change, so the answer and
// the monitors already show it. A failure is logged: every backend also
// applies them on the change's NOTIFY, and again within a minute.
func (s *Service) applyNow(ctx context.Context) {
	if _, err := s.Apply(ctx); err != nil {
		s.log.ErrorContext(ctx, "applying maintenance windows failed", "error", err)
	}
}

// writeWindow answers with one window as stored now.
func (s *Service) writeWindow(w http.ResponseWriter, r *http.Request, status int, id int64) {
	row, err := s.q.GetMaintenanceWindow(r.Context(), id)
	if err != nil {
		s.writeFailure(w, r, notFound(err))
		return
	}
	targets, err := targetsOf(r.Context(), s.q, id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read targets: %w", err))
		return
	}
	writeJSON(w, status, map[string]Window{"window": windowFrom(row, targets, s.now())})
}

// notFound turns "no rows" into errNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This maintenance window doesn't exist."})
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
	case errors.Is(err, errNotActive):
		writeError(w, http.StatusConflict, apiError{Error: "This maintenance window is not in effect now.", Code: "not_active"})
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
