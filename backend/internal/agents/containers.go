package agents

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// An agent reports the Docker containers on its host with its polls
// (PUT /api/agent/v1/containers), and the monitor editor offers them for a
// docker monitor (GET /api/agents/{id}/containers). Only the names are
// kept, and only the newest report.

// maxContainersBody bounds a report's body: the most names at their
// longest, quoted, fit with room to spare.
const maxContainersBody = 512 << 10

// Containers is the answer of GET /api/agents/{id}/containers: the Docker
// containers on an agent's host, by name. Names is null until the agent
// reports; Error says why it couldn't list them.
type Containers struct {
	Names []string `json:"names"`
	Error string   `json:"error"`
}

// serveContainers stores the containers an agent reported, and answers
// 204.
func (s *Service) serveContainers(w http.ResponseWriter, r *http.Request, a agentapi.Agent) {
	var in agentapi.Containers
	if !readJSONUpTo(w, r, &in, maxContainersBody) {
		return
	}
	names, msg := checkContainers(in.Names)
	if msg != "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"names": msg}})
		return
	}
	err := s.q.SetAgentContainers(r.Context(), store.SetAgentContainersParams{
		ID: a.ID, Containers: names, ContainersError: check.Message(in.Error),
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("store containers: %w", err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkContainers sorts the reported names and drops repeats, or says what
// is wrong with them.
func checkContainers(names []string) ([]string, string) {
	if len(names) > agentapi.MaxContainers {
		return nil, "Send at most " + strconv.Itoa(agentapi.MaxContainers) + " names."
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || len(n) > agentapi.MaxContainerName {
			return nil, "Send names of 1 to " + strconv.Itoa(agentapi.MaxContainerName) + " characters."
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return slices.Compact(out), ""
}

// serveAgentContainers answers the containers an agent last reported. Any
// signed-in user may read them, like the agent's name: they pick from them
// in the monitor editor.
func (s *Service) serveAgentContainers(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	row, err := s.q.GetAgentContainers(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeNotFound(w)
		return
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read containers: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, Containers{Names: row.Containers, Error: row.ContainersError})
}
