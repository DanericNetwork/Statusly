package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// A test runs a monitor's check once from a draft, before it is saved, so
// a mistake in its settings never counts against its uptime. It runs on
// this server, or on an online agent (?location=), and stores nothing: no
// result, no status change, no alert.
//
// A test on an agent goes through the agent_tests table, since the agent
// may poll another backend than the one the request came to: the request
// queues the test and wakes the agent's long poll of GET
// /api/agent/v1/tests (NOTIFY agent_tests_queued), the agent runs the check
// and posts the result, and the request, which reads the row until then,
// answers it and deletes the row.

const (
	// MaxTestTimeout caps how long a test waits for its target, so a draft
	// with a long timeout doesn't hold the request open for minutes.
	MaxTestTimeout = 30 * time.Second
	// AgentTestPickup is how long an agent has to take a test queued for
	// it. A running agent long-polls for tests, so it takes one at once;
	// one that doesn't within this time is reconnecting, or older than
	// tests.
	AgentTestPickup = 10 * time.Second
	// agentTestSlack is how long past the test's timeout the agent's
	// answer may take to arrive.
	agentTestSlack = 5 * time.Second
	// agentTestPoll is how often a request reads its test's row.
	agentTestPoll = 200 * time.Millisecond
	// staleAgentTest is the age past which a test row is one a stopped
	// backend left behind: every test is answered or given up on long
	// before.
	staleAgentTest = 10 * time.Minute
)

// TestResult is what a test found.
type TestResult struct {
	Status    check.Status `json:"status"`
	LatencyMs int64        `json:"latency_ms"`
	Message   string       `json:"message"`
}

// serveTestNew tests a draft for a new monitor, with the body of a POST
// /api/monitors.
func (s *Service) serveTestNew(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	v := defaults()
	v.apply(in)
	res, err := s.test(r.Context(), v, "", nil, testLocation(r))
	s.writeTest(w, r, res, err)
}

// serveTestEdit tests a draft for a stored monitor, with the body of a PATCH
// /api/monitors/{id}: a field left out, a secret too, keeps its stored
// value.
func (s *Service) serveTestEdit(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in input
	if !readJSON(w, r, &in) {
		return
	}
	res, err := s.testStored(r.Context(), id, in, testLocation(r))
	s.writeTest(w, r, res, err)
}

// testLocation reads where to test from, ?location=: this server unless it
// names an agent.
func testLocation(r *http.Request) string {
	if l := r.URL.Query().Get("location"); l != "" {
		return l
	}
	return LocationMaster
}

func (s *Service) writeTest(w http.ResponseWriter, r *http.Request, res TestResult, err error) {
	if err != nil && r.Context().Err() != nil {
		return // the browser went away
	}
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]TestResult{"result": res})
}

// testStored tests in applied to the stored monitor id.
func (s *Service) testStored(ctx context.Context, id int64, in input, location string) (TestResult, error) {
	old, err := s.q.GetMonitor(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, errNotFound
	}
	if err != nil {
		return TestResult{}, err
	}
	if old.HostOfAgent != nil {
		return TestResult{}, errHostMonitor
	}
	v := valuesFrom(old, nil)
	if !present(in.Config) {
		if v.config, err = s.open(old.Type, old.Config); err != nil {
			return TestResult{}, err
		}
	}
	v.apply(in)
	return s.test(ctx, v, old.Type, old.Config, location)
}

// test runs v's check once at location, with the secrets v's config leaves
// out taken from prev, the stored config of type prevType. Only the
// settings a check uses are validated: a draft without a name can be
// tested. A validation problem is an *invalidError.
func (s *Service) test(ctx context.Context, v values, prevType string, prev json.RawMessage, location string) (TestResult, error) {
	fields := testFields(s.validate(v))
	if fields == nil {
		fields = s.testable(v.typ)
	}
	agentID, onAgent := agentOf(location)
	if !onAgent && location != LocationMaster {
		if fields == nil {
			fields = map[string]string{}
		}
		fields["location"] = "Test from this server or from an agent."
	}
	if fields != nil {
		return TestResult{}, &invalidError{fields: fields}
	}
	if onAgent {
		if err := s.agentCanTest(ctx, agentID); err != nil {
			return TestResult{}, err
		}
	}
	// Sealing applies the rules of a save: a secret left out is the stored
	// one, and a mask sent back is refused.
	sealed, fields, err := s.seal(v.typ, v.config, prevType, prev)
	if err != nil {
		return TestResult{}, err
	}
	if fields != nil {
		return TestResult{}, &invalidError{fields: fields}
	}
	timeout := min(time.Duration(v.timeout)*time.Second, MaxTestTimeout)
	if onAgent {
		return s.testOnAgent(ctx, agentID, v.typ, sealed, timeout)
	}
	config, err := s.open(v.typ, sealed)
	if err != nil {
		return TestResult{}, err
	}
	c, _ := s.checks.Lookup(v.typ)
	res := check.Run(ctx, c, config, timeout, s.log.With("type", v.typ, "test", true))
	return TestResult{
		Status:    res.Status,
		LatencyMs: min(res.Latency.Milliseconds(), math.MaxInt32),
		Message:   res.Message,
	}, nil
}

// testFields keeps the validation problems of the settings a check uses:
// its type, its config and its timeout.
func testFields(fields map[string]string) map[string]string {
	var out map[string]string
	for k, msg := range fields {
		if k == "type" || k == "config" || strings.HasPrefix(k, "config.") || k == "timeout_seconds" {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = msg
		}
	}
	return out
}

// testable returns why a type of a valid draft can't be tested, or nil.
// An agent-only type checks the server its agent runs on, and keeps what
// it saw between checks there, so a test would disturb the monitor.
func (s *Service) testable(typ string) map[string]string {
	if _, pushed := s.pushed(typ); pushed {
		return map[string]string{"type": "A push monitor waits for pushes, so there is nothing to test."}
	}
	if s.agentOnly(typ) {
		return map[string]string{"type": "This monitor type checks the server its agent runs on, so it can't be tested."}
	}
	return nil
}

// agentCanTest returns an *invalidError under location unless the agent
// exists and is online, so it polls for tests.
func (s *Service) agentCanTest(ctx context.Context, agentID int64) error {
	a, err := s.q.GetAgent(ctx, agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &invalidError{fields: map[string]string{"location": "This agent doesn't exist."}}
	}
	if err != nil {
		return err
	}
	switch a.Status {
	case "online":
		return nil
	case "pending":
		return &invalidError{fields: map[string]string{"location": "This agent isn't enrolled yet, so it can't run a test."}}
	default:
		return &invalidError{fields: map[string]string{"location": "This agent is offline, so it can't run a test."}}
	}
}

// testOnAgent queues a test of the sealed config for an agent and waits
// for its answer: the agent must take it within s.testPickup and answer
// within the timeout and agentTestSlack after that. An agent that doesn't
// is an *invalidError under location. The test's row is deleted either
// way.
func (s *Service) testOnAgent(ctx context.Context, agentID int64, typ string, sealed json.RawMessage, timeout time.Duration) (TestResult, error) {
	now := s.now()
	var id int64
	err := s.inTx(ctx, func(q *store.Queries) error {
		if err := q.DeleteStaleAgentTests(ctx, now.Add(-staleAgentTest)); err != nil {
			return err
		}
		var err error
		id, err = q.QueueAgentTest(ctx, store.QueueAgentTestParams{
			AgentID: agentID, Type: typ, Config: sealed, TimeoutSeconds: int32(timeout / time.Second), //nolint:gosec // at most MaxTestTimeout
			Now: now, ExpiresAt: now.Add(s.testPickup),
		})
		if err != nil {
			return err
		}
		return q.NotifyAgentTestQueued(ctx, agentID)
	})
	if err != nil {
		return TestResult{}, err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.q.DeleteAgentTest(ctx, id); err != nil {
			s.log.WarnContext(ctx, "deleting an agent test failed", "test_id", id, "error", err)
		}
	}()

	// The waits run on this backend's clock, not on s.now, which only
	// stamps the rows.
	pickup := time.Now().Add(s.testPickup)
	var answerBy time.Time
	tick := time.NewTicker(agentTestPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return TestResult{}, ctx.Err()
		case <-tick.C:
		}
		row, err := s.q.GetAgentTest(ctx, id)
		if err != nil {
			return TestResult{}, err
		}
		if row.FinishedAt != nil {
			res := TestResult{Status: check.Down, Message: row.Message}
			if row.Status != nil {
				res.Status = check.Status(*row.Status)
			}
			if row.LatencyMs != nil {
				res.LatencyMs = int64(*row.LatencyMs)
			}
			return res, nil
		}
		switch {
		case row.ClaimedAt == nil && time.Now().After(pickup):
			return TestResult{}, &invalidError{fields: map[string]string{
				"location": "The agent didn't take the test. It may be reconnecting, or older than this server: update it.",
			}}
		case row.ClaimedAt != nil && answerBy.IsZero():
			answerBy = time.Now().Add(timeout + agentTestSlack)
		case !answerBy.IsZero() && time.Now().After(answerBy):
			return TestResult{}, &invalidError{fields: map[string]string{"location": "The agent took the test but didn't answer in time."}}
		}
	}
}

// ClaimAgentTests hands an agent the tests queued for it, with their
// secrets in the clear, since the agent checks with them. Each test is
// handed out once. A test whose config doesn't decrypt is left out with a
// warning; its request gives up on it.
func (s *Service) ClaimAgentTests(ctx context.Context, agentID int64, now time.Time) ([]agentapi.Test, error) {
	rows, err := s.q.ClaimAgentTests(ctx, store.ClaimAgentTestsParams{AgentID: agentID, Now: now})
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.Test, 0, len(rows))
	for _, row := range rows {
		config, err := s.open(row.Type, row.Config)
		if err != nil {
			s.log.WarnContext(ctx, "left a test out for an agent", "test_id", row.ID, "agent_id", agentID, "error", err)
			continue
		}
		out = append(out, agentapi.Test{ID: row.ID, Type: row.Type, Config: config, TimeoutSeconds: row.TimeoutSeconds})
	}
	return out, nil
}

// FinishAgentTest stores the result of a test the agent took, for the
// request waiting for it. It reports false when there is no such test
// waiting for this agent's answer: it was answered already, or its request
// gave up on it.
func (s *Service) FinishAgentTest(ctx context.Context, agentID, testID int64, res agentapi.TestResult, now time.Time) (bool, error) {
	n, err := s.q.FinishAgentTest(ctx, store.FinishAgentTestParams{
		ID: testID, AgentID: agentID, Now: now, Status: res.Status, LatencyMs: res.LatencyMs, Message: check.Message(res.Message),
	})
	return n > 0, err
}
