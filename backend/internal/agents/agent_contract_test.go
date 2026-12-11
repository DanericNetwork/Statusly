package agents

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
)

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

// The real agent against the real master: it enrolls with a token, gets
// the HTTP monitor assigned to it, checks it and sends the result, which
// the master records under the agent with the version the agent runs.
func TestAgentAgainstTheMaster(t *testing.T) {
	e := newEnv(t)
	e.now = time.Now()
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, enrollment := admin.create("Office")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	got := admin.do(http.MethodPost, "/api/monitors", map[string]any{
		"name": "Intranet", "type": "http", "config": map[string]any{"url": target.URL},
		"location": strconv.FormatInt(a.ID, 10), "channel_ids": []int64{},
	})
	want(t, got, http.StatusCreated)
	m := decode[monitor.Monitor](t, got.body["monitor"])

	dir := t.TempDir()
	enrolled, err := agent.Enroll(t.Context(), agent.EnrollOptions{
		StateDir: dir, Master: e.srv.URL + "/", Token: enrollment.Token, Version: "v2.0.0", Logger: discardLog,
	})
	if err != nil || enrolled.ID != a.ID || enrolled.Name != "Office" {
		t.Fatalf("enroll: %+v %v", enrolled, err)
	}

	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- agent.Run(ctx, agent.Options{
			StateDir: dir, Version: "v2.0.1", Checks: checks, Logger: discardLog, PollWait: 100 * time.Millisecond,
		})
	}()
	deadline := time.Now().Add(15 * time.Second)
	for e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1 AND source = $2 AND status = 'up'",
		m.ID, strconv.FormatInt(a.ID, 10)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no result from the agent")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("run: %v", err)
	}

	if s := e.monitorStatus(m.ID); s != "up" {
		t.Errorf("monitor status %q, want up", s)
	}
	got = admin.do(http.MethodGet, "/api/admin/agents", nil)
	want(t, got, http.StatusOK)
	if l := decode[[]Agent](t, got.body["agents"])[0]; l.Version != "v2.0.1" || l.Status != StatusOnline {
		t.Errorf("agent after running %+v", l)
	}
}
