package agents

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Tests: the monitor editor can test a draft from an agent (see
// internal/monitor, trial.go). The agent long-polls GET
// /api/agent/v1/tests beside its config poll, runs each test it gets at
// once and posts the result to POST /api/agent/v1/tests/{id}.

const (
	// TestsQueuedChannel is the NOTIFY channel of a test queued for an
	// agent (internal/monitor sends it); it answers waiting test polls.
	TestsQueuedChannel = "agent_tests_queued"
	// maxTestResultBody bounds a test result's body: a short message.
	maxTestResultBody = 16 << 10
)

// serveTests answers the tests queued for an agent, agentapi.Tests, and
// hands each out once. With ?wait= (a Go duration such as 60s, at most
// agentapi.PollInterval) and none queued, it waits for one, and answers
// none when the wait runs out.
func (s *Service) serveTests(w http.ResponseWriter, r *http.Request, a agentapi.Agent) {
	wait, ok := parseWait(r.URL.Query().Get("wait"))
	if !ok {
		writeError(w, http.StatusBadRequest, apiError{
			Error:  "Use wait=<duration>, such as wait=60s, of at most " + agentapi.PollInterval.String() + ".",
			Fields: map[string]string{"wait": "Use a duration such as 60s."},
		})
		return
	}
	ctx := r.Context()
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	for {
		queued := s.tests.next()
		tests, err := s.monitors.ClaimAgentTests(ctx, a.ID, s.now())
		if err != nil {
			s.internalError(w, r, fmt.Errorf("claim tests: %w", err))
			return
		}
		if len(tests) > 0 || wait == 0 {
			writeJSON(w, http.StatusOK, agentapi.Tests{Tests: tests})
			return
		}
		select {
		case <-queued:
		case <-timeout.C:
			writeJSON(w, http.StatusOK, agentapi.Tests{Tests: tests})
			return
		case <-ctx.Done():
			return // the agent went away, or the server is shutting down
		}
	}
}

// serveTestResult stores what a test the agent took found, and answers
// 204. A test that isn't waiting for this agent's answer, because it was
// answered or its request gave up on it, gets 404.
func (s *Service) serveTestResult(w http.ResponseWriter, r *http.Request, a agentapi.Agent) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, apiError{Error: "This test isn't waiting for an answer."})
		return
	}
	var in agentapi.TestResult
	if !readJSONUpTo(w, r, &in, maxTestResultBody) {
		return
	}
	if in.Status != string(check.Up) && in.Status != string(check.Down) {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"status": "Use up or down."}})
		return
	}
	if in.LatencyMs != nil && *in.LatencyMs < 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: map[string]string{"latency_ms": "Use 0 or more."}})
		return
	}
	stored, err := s.monitors.FinishAgentTest(r.Context(), a.ID, id, in, s.now())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("store test result: %w", err))
		return
	}
	if !stored {
		writeError(w, http.StatusNotFound, apiError{Error: "This test isn't waiting for an answer."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
