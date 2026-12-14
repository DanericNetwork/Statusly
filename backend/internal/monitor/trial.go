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

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// A test runs a monitor's check once from a draft, before it is saved, so
// a mistake in its settings never counts against its uptime. It runs on
// this server and stores nothing: no result, no status change, no alert.

// MaxTestTimeout caps how long a test waits for its target, so a draft
// with a long timeout doesn't hold the request open for minutes.
const MaxTestTimeout = 30 * time.Second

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
	res, err := s.test(r.Context(), v, "", nil)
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
	res, err := s.testStored(r.Context(), id, in)
	s.writeTest(w, r, res, err)
}

func (s *Service) writeTest(w http.ResponseWriter, r *http.Request, res TestResult, err error) {
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]TestResult{"result": res})
}

// testStored tests in applied to the stored monitor id.
func (s *Service) testStored(ctx context.Context, id int64, in input) (TestResult, error) {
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
	return s.test(ctx, v, old.Type, old.Config)
}

// test runs v's check once, with the secrets v's config leaves out taken
// from prev, the stored config of type prevType. Only the settings a check
// uses are validated: a draft without a name can be tested. A validation
// problem is an *invalidError.
func (s *Service) test(ctx context.Context, v values, prevType string, prev json.RawMessage) (TestResult, error) {
	fields := testFields(s.validate(v))
	if fields == nil {
		fields = s.testable(v.typ)
	}
	if fields != nil {
		return TestResult{}, &invalidError{fields: fields}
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
	config, err := s.open(v.typ, sealed)
	if err != nil {
		return TestResult{}, err
	}
	c, _ := s.checks.Lookup(v.typ)
	timeout := min(time.Duration(v.timeout)*time.Second, MaxTestTimeout)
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

// testable returns why a type of a valid draft can't be tested here, or
// nil.
func (s *Service) testable(typ string) map[string]string {
	if _, pushed := s.pushed(typ); pushed {
		return map[string]string{"type": "A push monitor waits for pushes, so there is nothing to test."}
	}
	if s.agentOnly(typ) {
		return map[string]string{"type": "This monitor type runs on an agent, so it can't be tested from this server."}
	}
	return nil
}
