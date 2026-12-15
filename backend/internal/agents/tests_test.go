package agents

import (
	"context"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// A draft tested from an agent reaches the agent through its long poll,
// once, with its secrets in the clear; the agent's answer is the test's
// result, and nothing of the test stays.
func TestAgentRunsTests(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { e.s.Run(ctx) })
	defer running.Wait()
	defer cancel()
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	member := e.signUp("ada@example.com", auth.RoleMember)
	a, credential := e.enrolled(admin, "Office")
	_, other := e.enrolled(admin, "Lab")
	const ip = "203.0.113.7"

	// With nothing queued, the poll answers none once its wait runs out.
	got := e.agent(http.MethodGet, agentapi.TestsPath+"?wait=50ms", credential, ip, nil)
	want(t, got, http.StatusOK)
	if tests := decode[agentapi.Tests](t, got.body); len(tests.Tests) != 0 {
		t.Fatalf("tests %s, want none", got.raw)
	}

	// The poll waits, and answers as soon as a test is queued.
	polled := make(chan answer, 1)
	go func() { polled <- e.agent(http.MethodGet, agentapi.TestsPath+"?wait=20s", credential, ip, nil) }()
	tested := make(chan answer, 1)
	go func() {
		tested <- member.do(http.MethodPost, "/api/monitors/test?location="+strconv.FormatInt(a.ID, 10), map[string]any{
			"type": "http", "config": map[string]any{"url": "https://intranet.example/health"}, "timeout_seconds": 5,
		})
	}()
	got = <-polled
	want(t, got, http.StatusOK)
	tests := decode[agentapi.Tests](t, got.body).Tests
	if len(tests) != 1 || tests[0].Type != "http" || tests[0].TimeoutSeconds != 5 ||
		string(tests[0].Config) != `{"url":"https://intranet.example/health"}` {
		t.Fatalf("tests %s", got.raw)
	}
	path := agentapi.TestsPath + "/" + strconv.FormatInt(tests[0].ID, 10)

	// Handed out once: neither this agent nor another gets it again.
	got = e.agent(http.MethodGet, agentapi.TestsPath, credential, ip, nil)
	if want(t, got, http.StatusOK); len(decode[agentapi.Tests](t, got.body).Tests) != 0 {
		t.Errorf("the test was handed out twice: %s", got.raw)
	}
	got = e.agent(http.MethodGet, agentapi.TestsPath, other, ip, nil)
	if want(t, got, http.StatusOK); len(decode[agentapi.Tests](t, got.body).Tests) != 0 {
		t.Errorf("another agent got the test: %s", got.raw)
	}

	want(t, e.agent(http.MethodPost, path, credential, ip, map[string]any{"status": "sideways"}), http.StatusUnprocessableEntity)
	want(t, e.agent(http.MethodPost, path, other, ip, map[string]any{"status": "up"}), http.StatusNotFound)
	want(t, e.agent(http.MethodPost, path, "", ip, map[string]any{"status": "up"}), http.StatusUnauthorized)
	want(t, e.agent(http.MethodPost, path, credential, ip, map[string]any{
		"status": "down", "latency_ms": 42, "message": "connection refused",
	}), http.StatusNoContent)
	want(t, e.agent(http.MethodPost, path, credential, ip, map[string]any{"status": "up"}), http.StatusNotFound)

	got = <-tested
	want(t, got, http.StatusOK)
	if res, wantRes := got.body["result"], map[string]any{"status": "down", "latency_ms": 42.0, "message": "connection refused"}; !reflect.DeepEqual(res, wantRes) {
		t.Errorf("result %v, want %v", res, wantRes)
	}
	if n := e.count("SELECT count(*) FROM agent_tests"); n != 0 {
		t.Errorf("%d tests left, want none", n)
	}
	if n := e.count("SELECT count(*) FROM check_results"); n != 0 {
		t.Errorf("%d results stored, want none", n)
	}
}
