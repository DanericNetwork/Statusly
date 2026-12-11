package agents

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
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
		"locations": []string{strconv.FormatInt(a.ID, 10)}, "channel_ids": []int64{},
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

// Acceptance, against the real master: with the master stopped, an agent
// monitor going down makes exactly one alert, from the agent; once the
// master is back it logs that alert as sent by the agent and doesn't send
// it again. The monitor checks every 20 seconds (the shortest interval),
// so this takes about that long.
func TestLocalAlertsAgainstTheMaster(t *testing.T) {
	e := newEnv(t)
	e.now = time.Now()
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, enrollment := admin.create("Office")
	loc := strconv.FormatInt(a.ID, 10)

	var targetDown atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if targetDown.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	var mu sync.Mutex
	var alerts []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var p struct {
			Event string `json:"event"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		alerts = append(alerts, p.Event)
		mu.Unlock()
	}))
	defer hook.Close()
	count := func(event string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, a := range alerts {
			if a == event {
				n++
			}
		}
		return n
	}

	ch := admin.addChannel("Ops", "webhook", map[string]any{"url": hook.URL})
	got := admin.do(http.MethodPost, "/api/monitors", map[string]any{
		"name": "Intranet", "type": "http", "config": map[string]any{"url": target.URL},
		"locations": []string{loc}, "channel_ids": []int64{ch}, "interval_seconds": 20, "timeout_seconds": 5,
	})
	want(t, got, http.StatusCreated)
	m := decode[monitor.Monitor](t, got.body["monitor"])
	want(t, admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": true, "local_alert_channel_ids": []int64{ch}}), http.StatusOK)

	// The agent reaches the master through a switch that stops it.
	var masterStopped atomic.Bool
	master, err := url.Parse(e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(master)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if masterStopped.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer front.Close()

	dir := t.TempDir()
	if _, err := agent.Enroll(t.Context(), agent.EnrollOptions{
		StateDir: dir, Master: front.URL, Token: enrollment.Token, Version: "v2.0.0", Logger: discardLog,
	}); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	types := notify.NewRegistry()
	types.Register(webhook.Type, webhook.New("test"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- agent.Run(ctx, agent.Options{
			StateDir: dir, Version: "v2.0.0", Checks: checks, Logger: discardLog, PollWait: 100 * time.Millisecond,
			Notifiers: types, MasterGrace: time.Second,
		})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	waitUntil := func(what string, limit time.Duration, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(limit)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitUntil("the first check at the master", 15*time.Second, func() bool { return e.monitorStatus(m.ID) == "up" })

	masterStopped.Store(true)
	targetDown.Store(true)
	waitUntil("the down alert from the agent", 40*time.Second, func() bool { return count("monitor_down") == 1 })
	if n := count("master_unreachable"); n != 1 {
		t.Errorf("%d master unreachable alerts, want 1", n)
	}

	masterStopped.Store(false)
	waitUntil("the down result at the master", 15*time.Second, func() bool { return e.monitorStatus(m.ID) == "down" })
	var sentBy *string
	var next *time.Time
	err = e.pool.QueryRow(t.Context(), `SELECT sent_by, next_attempt_at FROM notifications
		WHERE event = 'monitor_down' AND channel_id = $1`, ch).Scan(&sentBy, &next)
	if err != nil {
		t.Fatal(err)
	}
	if sentBy == nil || *sentBy != loc || next != nil {
		t.Errorf("the master's down alert: sent_by %v, next attempt %v; want it logged as sent by the agent", sentBy, next)
	}
	waitUntil("the master reachable alert", 15*time.Second, func() bool { return count("master_reachable") == 1 })
	if n := count("monitor_down"); n != 1 {
		t.Errorf("%d down alerts in all, want 1", n)
	}
}
