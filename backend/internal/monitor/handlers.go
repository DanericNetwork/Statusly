package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Routes returns the /api/monitors and /api/servers routes, signed in with
// CSRF on writes, and the push route, which needs neither: its token is
// the key.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/monitors":                     member(s.serveList),
		"GET /api/monitors/summary":             member(s.serveSummary),
		"POST /api/monitors":                    member(s.serveCreate),
		"POST /api/monitors/test":               member(s.serveTestNew),
		"GET /api/monitors/{id}":                member(s.serveGet),
		"GET /api/monitors/{id}/stats":          member(s.serveStats),
		"GET /api/monitors/{id}/locations":      member(s.serveLocations),
		"GET /api/monitors/{id}/server-metrics": member(s.serveServerMetrics),
		"GET /api/monitors/{id}/results":        member(s.serveResults),
		"GET /api/monitors/{id}/outages":        member(s.serveOutages),
		"GET /api/monitors/{id}/notifications":  member(s.serveNotifications),
		"PATCH /api/monitors/{id}":              member(s.serveUpdate),
		"DELETE /api/monitors/{id}":             member(s.serveDelete),
		"POST /api/monitors/{id}/pause":         member(s.change(s.pause)),
		"POST /api/monitors/{id}/resume":        member(s.change(s.resume)),
		"POST /api/monitors/{id}/push-token":    member(s.change(s.regeneratePushToken)),
		"POST /api/monitors/{id}/test":          member(s.serveTestEdit),
		"GET /api/push/{token}":                 http.HandlerFunc(s.servePush),
		"POST /api/push/{token}":                http.HandlerFunc(s.servePush),
		"GET /api/servers":                      member(s.serveServers),
		"GET /api/servers/{id}":                 member(s.serveServer),
		"GET /api/servers/{id}/metrics":         member(s.serveServerHistory),
	}
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request, _ auth.User) {
	rows, err := s.q.ListMonitors(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitors: %w", err))
		return
	}
	links, err := s.q.ListMonitorChannelLinks(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitor channels: %w", err))
		return
	}
	places, err := s.q.ListMonitorLocationNames(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitor locations: %w", err))
		return
	}
	channels := map[int64][]int64{}
	for _, l := range links {
		channels[l.MonitorID] = append(channels[l.MonitorID], l.ChannelID)
	}
	locations := map[int64][]string{}
	for _, p := range places {
		locations[p.MonitorID] = append(locations[p.MonitorID], p.Location)
	}
	monitors := make([]Monitor, len(rows))
	for i, row := range rows {
		monitors[i] = s.monitorFrom(row, channels[row.ID], locations[row.ID])
	}
	writeJSON(w, http.StatusOK, map[string][]Monitor{"monitors": monitors})
}

func (s *Service) serveGet(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetMonitor(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	if s.writeFailure(w, r, err) {
		return
	}
	s.writeMonitor(w, r, http.StatusOK, row)
}

// serveCreate stores a new monitor. name and type are required; the rest
// has defaults.
func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := defaults()
	v.apply(in)
	if fields := s.validate(v); fields != nil {
		writeInvalid(w, fields)
		return
	}
	row, err := s.create(r.Context(), v)
	if s.writeFailure(w, r, err) {
		return
	}
	s.writeMonitor(w, r, http.StatusCreated, row)
}

// serveUpdate changes the fields that are sent and keeps the rest. The
// result is validated as a whole, so changing the type needs a config that
// fits it.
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
	row, err := s.update(r.Context(), id, in)
	if s.writeFailure(w, r, err) {
		return
	}
	s.writeMonitor(w, r, http.StatusOK, row)
}

func (s *Service) serveDelete(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.writeFailure(w, r, s.remove(r.Context(), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// change serves a body-less action on one monitor, such as pause.
func (s *Service) change(f func(context.Context, int64) (store.Monitor, error)) func(http.ResponseWriter, *http.Request, auth.User) {
	return func(w http.ResponseWriter, r *http.Request, _ auth.User) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		row, err := f(r.Context(), id)
		if s.writeFailure(w, r, err) {
			return
		}
		s.writeMonitor(w, r, http.StatusOK, row)
	}
}

// writeMonitor answers with one monitor, its notification channels and
// where it runs from.
func (s *Service) writeMonitor(w http.ResponseWriter, r *http.Request, status int, row store.Monitor) {
	channels, err := s.q.ListMonitorChannelIDs(r.Context(), row.ID)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitor channels: %w", err))
		return
	}
	locations, err := s.q.ListMonitorLocations(r.Context(), row.ID)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list monitor locations: %w", err))
		return
	}
	writeJSON(w, status, map[string]Monitor{"monitor": s.monitorFrom(row, channels, locations)})
}

func writeInvalid(w http.ResponseWriter, fields map[string]string) {
	writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This monitor doesn't exist."})
}

// writeFailure answers for err and reports whether there was one.
func (s *Service) writeFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	switch inv, invalid := errors.AsType[*invalidError](err); {
	case invalid:
		writeInvalid(w, inv.fields)
	case errors.Is(err, errNotFound):
		writeNotFound(w)
	case errors.Is(err, errHostMonitor):
		writeError(w, http.StatusConflict, apiError{
			Error: "This monitor checks an agent's host. Change it in the agent's settings.", Code: "host_monitor",
		})
	case errors.Is(err, errNotPushed):
		writeError(w, http.StatusConflict, apiError{Error: "Only push monitors have a push token.", Code: "not_push_monitor"})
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
