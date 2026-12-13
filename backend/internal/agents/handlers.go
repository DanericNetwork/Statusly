package agents

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/DanericNetwork/statusly/backend/internal/store"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// AdminRoutes returns the /api/admin/agents routes: admins only, with
// CSRF on writes. Members get 403, so they never see an enrollment token.
func (s *Service) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	admin := func(h func(http.ResponseWriter, *http.Request)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(h)).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/agents":                        admin(s.serveList),
		"POST /api/admin/agents":                       admin(s.serveCreate),
		"PATCH /api/admin/agents/{id}":                 admin(s.serveUpdate),
		"DELETE /api/admin/agents/{id}":                admin(s.serveDelete),
		"POST /api/admin/agents/{id}/enrollment-token": admin(s.serveEnrollmentToken),
		"POST /api/admin/agents/builtin":               admin(s.serveRestoreBuiltin),
	}
}

// withEnrollment answers a new token, the only time it is shown.
type withEnrollment struct {
	Agent      Agent      `json:"agent"`
	Enrollment Enrollment `json:"enrollment"`
}

func (s *Service) serveList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.q.ListAgents(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list agents: %w", err))
		return
	}
	hosts, err := s.hostChecks(r.Context(), s.q)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	restored, err := s.restoredAt(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	builtin, err := s.builtinState(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	agents := make([]Agent, len(rows))
	for i, row := range rows {
		agents[i] = agentFrom(row, hosts[row.ID])
		agents[i].Reconnected = reconnected(row, restored)
	}
	writeJSON(w, http.StatusOK, struct {
		Agents  []Agent      `json:"agents"`
		Builtin BuiltinState `json:"builtin"`
	}{agents, builtin})
}

func (s *Service) serveCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	row, enrollment, err := s.create(r.Context(), in.Name)
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, withEnrollment{Agent: agentFrom(row, nil), Enrollment: enrollment})
}

// serveUpdate changes the fields that are sent and keeps the rest.
func (s *Service) serveUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in change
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
	s.writeAgent(w, r, row)
}

// serveDelete revokes an agent: it is removed with its credential.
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

// serveEnrollmentToken makes a new enrollment token, which replaces the
// open one. An enrolled agent keeps its credential until the new token is
// used.
func (s *Service) serveEnrollmentToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, enrollment, err := s.newEnrollmentToken(r.Context(), id)
	if s.writeFailure(w, r, err) {
		return
	}
	hosts, err := s.hostChecks(r.Context(), s.q)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, withEnrollment{Agent: agentFrom(row, hosts[row.ID]), Enrollment: enrollment})
}

// writeAgent answers with one agent and the check of its host.
func (s *Service) writeAgent(w http.ResponseWriter, r *http.Request, row store.Agent) {
	s.writeAgentStatus(w, r, row, http.StatusOK)
}

func (s *Service) writeAgentStatus(w http.ResponseWriter, r *http.Request, row store.Agent, status int) {
	hosts, err := s.hostChecks(r.Context(), s.q)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, status, map[string]Agent{"agent": agentFrom(row, hosts[row.ID])})
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This agent doesn't exist."})
}

// writeFailure answers for err and reports whether there was one.
func (s *Service) writeFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	builtin, isBuiltin := errors.AsType[*errBuiltin](err)
	switch inv, invalid := errors.AsType[*invalidError](err); {
	case isBuiltin:
		writeError(w, http.StatusConflict, apiError{Error: builtin.msg, Code: "builtin"})
	case invalid:
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: inv.fields})
	case errors.Is(err, errNotFound):
		writeNotFound(w)
	case errors.Is(err, errNameTaken):
		const msg = "An agent with this name already exists."
		writeError(w, http.StatusConflict, apiError{Error: msg, Fields: map[string]string{"name": msg}, Code: "name_taken"})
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
