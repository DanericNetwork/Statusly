package notification

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Routes returns the /api/notifications routes, signed in with CSRF on
// writes.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/notifications/types":               member(s.serveTypes),
		"GET /api/notifications/channels":            member(s.serveList),
		"POST /api/notifications/channels":           member(s.serveCreate),
		"PATCH /api/notifications/channels/{id}":     member(s.serveUpdate),
		"DELETE /api/notifications/channels/{id}":    member(s.serveDelete),
		"POST /api/notifications/channels/{id}/test": member(s.serveTestChannel),
		"POST /api/notifications/test":               member(s.serveTest),
	}
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request, _ auth.User) {
	rows, err := s.q.ListNotificationChannels(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list channels: %w", err))
		return
	}
	channels := make([]Channel, len(rows))
	for i, row := range rows {
		channels[i] = s.channelFrom(row)
	}
	writeJSON(w, http.StatusOK, map[string][]Channel{"channels": channels})
}

// typeInfo is a channel type as GET /api/notifications/types returns it.
// Available is false while the type needs something set up first, such as
// email without the SMTP settings; a new channel of it is refused then.
type typeInfo struct {
	Type      string `json:"type"`
	Available bool   `json:"available"`
}

func (s *Service) serveTypes(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	names := s.notifiers.Names()
	types := make([]typeInfo, len(names))
	for i, name := range names {
		n, _ := s.notifiers.Lookup(name)
		types[i] = typeInfo{Type: name, Available: notify.Available(n) == nil}
	}
	writeJSON(w, http.StatusOK, map[string][]typeInfo{"types": types})
}

// serveCreate stores a new channel. name and type are required; enabled
// defaults to true and is_default to false. A type that isn't available
// yet is refused.
func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := defaults()
	v.apply(in)
	fields := s.validate(v)
	if fields == nil {
		fields = s.unavailable(v.typ)
	}
	if fields != nil {
		writeInvalid(w, fields)
		return
	}
	row, err := s.create(r.Context(), v)
	if s.writeFailure(w, r, err) {
		return
	}
	s.writeChannel(w, http.StatusCreated, row)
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
	s.writeChannel(w, http.StatusOK, row)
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

// testResult is the answer of a test route: {"ok": true}, or {"ok":
// false, "error": "..."} with "fields" when the config is invalid. A failed
// test is a normal answer (200), so the page can show the error as is.
type testResult struct {
	OK     bool              `json:"ok"`
	Error  string            `json:"error,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeTest(w http.ResponseWriter, err error) {
	if err != nil {
		writeJSON(w, http.StatusOK, testResult{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, testResult{OK: true})
}

// serveTestChannel sends the test message to a saved channel at once, even
// when it is turned off.
func (s *Service) serveTestChannel(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetNotificationChannel(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	if s.writeFailure(w, r, err) {
		return
	}
	config, err := s.open(row.Type, row.Config)
	if err != nil {
		writeTest(w, fmt.Errorf("the stored secret %w", err))
		return
	}
	writeTest(w, s.sendTest(r.Context(), row.Type, config))
}

// testInput is the body of POST /api/notifications/test: a channel that
// isn't saved (yet), or the edited settings of a saved one. With
// channel_id, a secret left out of the config is taken from that channel,
// as on a save, so an edit can be tested before it is saved.
type testInput struct {
	Type      string          `json:"type"`
	Config    json.RawMessage `json:"config"`
	ChannelID *int64          `json:"channel_id"`
}

// serveTest sends the test message to an unsaved channel at once. Its
// secrets are sent as entered; a mask is refused like on a save.
func (s *Service) serveTest(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in testInput
	if !readJSON(w, r, &in) {
		return
	}
	var prevType string
	var prev json.RawMessage
	if in.ChannelID != nil {
		row, err := s.q.GetNotificationChannel(r.Context(), *in.ChannelID)
		if errors.Is(err, pgx.ErrNoRows) {
			err = errNotFound
		}
		if s.writeFailure(w, r, err) {
			return
		}
		prevType, prev = row.Type, row.Config
	}
	fields := s.validateConfig(in.Type, in.Config)
	config := in.Config
	if fields == nil {
		// Sealing finds a mask sent as a secret and fills in the kept ones;
		// opening the result gives the config to send.
		sealed, invalid, err := s.seal(in.Type, in.Config, prevType, prev)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		fields = invalid
		if fields == nil {
			if config, err = s.open(in.Type, sealed); err != nil {
				writeTest(w, fmt.Errorf("the stored secret %w", err))
				return
			}
		}
	}
	if fields != nil {
		writeJSON(w, http.StatusOK, testResult{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	writeTest(w, s.sendTest(r.Context(), in.Type, config))
}

func (s *Service) writeChannel(w http.ResponseWriter, status int, row store.NotificationChannel) {
	writeJSON(w, status, map[string]Channel{"channel": s.channelFrom(row)})
}

func writeInvalid(w http.ResponseWriter, fields map[string]string) {
	writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This channel doesn't exist."})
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
