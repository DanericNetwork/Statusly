package monitor

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
)

func testResultOf(t *testing.T, a answer) map[string]any {
	t.Helper()
	want(t, a, http.StatusOK)
	res, ok := a.body["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in %v", a.body)
	}
	return res
}

func wantFields(t *testing.T, a answer, fields ...string) {
	t.Helper()
	want(t, a, http.StatusUnprocessableEntity)
	got, _ := a.body["fields"].(map[string]any)
	if len(got) != len(fields) {
		t.Fatalf("fields %v, want %v", got, fields)
	}
	for _, f := range fields {
		if _, ok := got[f]; !ok {
			t.Fatalf("fields %v, want %v", got, fields)
		}
	}
}

// A draft's check runs once with its settings and answers what it found,
// without storing a monitor or a result.
func TestTestDraft(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	var deadline time.Duration
	e.checker.answer = func(ctx context.Context, target string) check.Result {
		d, _ := ctx.Deadline()
		deadline = time.Until(d)
		if target == "down.example" {
			return check.Result{Status: check.Down, Latency: 12 * time.Millisecond, Message: "  connection refused  "}
		}
		return check.Result{Status: check.Up, Latency: 34 * time.Millisecond}
	}

	// A draft without a name can be tested: only the check's settings count.
	res := testResultOf(t, e.do(http.MethodPost, "/api/monitors/test", map[string]any{
		"type": "test", "config": map[string]any{"target": "down.example"},
	}))
	if want := map[string]any{"status": "down", "latency_ms": 12.0, "message": "connection refused"}; !reflect.DeepEqual(res, want) {
		t.Errorf("down result %v, want %v", res, want)
	}
	if deadline > DefaultTimeout*time.Second || deadline < DefaultTimeout*time.Second-5*time.Second {
		t.Errorf("default timeout gave the check %v", deadline)
	}

	res = testResultOf(t, e.do(http.MethodPost, "/api/monitors/test", map[string]any{
		"type": "test", "config": map[string]any{"target": "up.example"}, "interval_seconds": 3600, "timeout_seconds": 600,
	}))
	if want := map[string]any{"status": "up", "latency_ms": 34.0, "message": ""}; !reflect.DeepEqual(res, want) {
		t.Errorf("up result %v, want %v", res, want)
	}
	if deadline > MaxTestTimeout {
		t.Errorf("a 600 s timeout gave the check %v, want at most %v", deadline, MaxTestTimeout)
	}

	if n := e.count("monitors"); n != 0 {
		t.Errorf("%d monitors stored, want none", n)
	}
	if n := e.count("check_results"); n != 0 {
		t.Errorf("%d results stored, want none", n)
	}
}

func TestTestDraftValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.checker.answer = func(context.Context, string) check.Result {
		t.Error("an invalid draft was checked")
		return check.Result{Status: check.Up}
	}
	for _, tt := range []struct {
		name   string
		body   map[string]any
		fields []string
	}{
		{"config", map[string]any{"type": "test", "config": map[string]any{}}, []string{"config.target"}},
		{"no type", map[string]any{"name": "x"}, []string{"type"}},
		{"timeout", map[string]any{"type": "test", "config": map[string]any{"target": "x"}, "timeout_seconds": 60}, []string{"timeout_seconds"}},
		{"push", map[string]any{"type": "push"}, []string{"type"}},
		{"agent only", map[string]any{"type": "host", "config": map[string]any{"target": "x"}}, []string{"type"}},
		{"mask as a secret", map[string]any{"type": "secret", "config": map[string]any{"token": crypt.Mask("tok_live_0123456789abcd")}}, []string{"config.token"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantFields(t, e.do(http.MethodPost, "/api/monitors/test", tt.body), tt.fields...)
		})
	}
}

// A draft of a stored monitor keeps what it leaves out, its secrets too,
// and testing it changes nothing about the monitor.
func TestTestStored(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	const token = "tok_live_0123456789abcd"
	m := e.create(map[string]any{"name": "API", "type": "secret", "config": map[string]any{"token": token, "port": 8080}})
	before := e.do(http.MethodGet, path(m, ""), nil)

	testResultOf(t, e.do(http.MethodPost, path(m, "/test"), map[string]any{"config": map[string]any{"port": 9090}}))
	e.secrets.mu.Lock()
	got := decode(t, e.secrets.last)
	e.secrets.mu.Unlock()
	if want := map[string]any{"token": token, "port": 9090.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("check got %v, want %v", got, want)
	}

	testResultOf(t, e.do(http.MethodPost, path(m, "/test"), map[string]any{}))
	e.secrets.mu.Lock()
	got = decode(t, e.secrets.last)
	e.secrets.mu.Unlock()
	if want := map[string]any{"token": token, "port": 8080.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("without a config the check got %v, want the stored %v", got, want)
	}

	wantFields(t, e.do(http.MethodPost, path(m, "/test"), map[string]any{"config": map[string]any{"token": crypt.Mask(token)}}), "config.token")

	if after := e.do(http.MethodGet, path(m, ""), nil); !reflect.DeepEqual(after.body, before.body) {
		t.Errorf("testing changed the monitor: %v, was %v", after.body, before.body)
	}
	if n := e.count("check_results"); n != 0 {
		t.Errorf("%d results stored, want none", n)
	}
	want(t, e.do(http.MethodPost, "/api/monitors/999/test", map[string]any{}), http.StatusNotFound)
}

// A test from an agent needs an online agent, and gives up, leaving
// nothing behind, when the agent doesn't take it. The master never checks
// it itself.
func TestTestFromAgent(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.checker.answer = func(context.Context, string) check.Result {
		t.Error("a test from an agent ran on the master")
		return check.Result{Status: check.Up}
	}
	e.s.testPickup = 300 * time.Millisecond
	_, online := e.onlineAgent("Office")
	pending := e.addAgent("Lab")
	_, offline := e.onlineAgent("Attic")
	if _, err := e.pool.Exec(t.Context(), "UPDATE agents SET status = 'offline' WHERE name = 'Attic'"); err != nil {
		t.Fatal(err)
	}
	draft := map[string]any{"type": "test", "config": map[string]any{"target": "x"}}
	for _, tt := range []struct {
		name, location string
		fields         []string
	}{
		{"not a location", "nowhere", []string{"location"}},
		{"unknown agent", "999", []string{"location"}},
		{"pending agent", pending, []string{"location"}},
		{"offline agent", offline, []string{"location"}},
		{"not taken", online, []string{"location"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantFields(t, e.do(http.MethodPost, "/api/monitors/test?location="+tt.location, draft), tt.fields...)
		})
	}
	if n := e.count("agent_tests"); n != 0 {
		t.Errorf("%d tests left, want none", n)
	}
	// An agent-only type isn't tested anywhere: it would disturb the
	// monitor on its agent.
	wantFields(t, e.do(http.MethodPost, "/api/monitors/test?location="+online, map[string]any{
		"type": "host", "config": map[string]any{"target": "x"},
	}), "type")
}
