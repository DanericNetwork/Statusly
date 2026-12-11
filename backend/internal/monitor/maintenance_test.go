package monitor

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

func (e *env) enterMaintenance(id int64, why string) {
	e.t.Helper()
	err := e.s.inTx(e.t.Context(), func(q *store.Queries) error {
		_, err := EnterMaintenance(e.t.Context(), q, id, e.now, why)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) leaveMaintenance(id int64) {
	e.t.Helper()
	err := e.s.inTx(e.t.Context(), func(q *store.Queries) error {
		_, err := LeaveMaintenance(e.t.Context(), q, id, e.now)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func answerUp(context.Context, string) check.Result { return check.Result{Status: check.Up} }

func answerDown(context.Context, string) check.Result {
	return check.Result{Status: check.Down, Message: "connection refused"}
}

// A monitor that goes down during maintenance keeps its checks as history
// but sends no alert and doesn't lower its uptime. Still down when the
// maintenance ends, it alerts once its retries are used up, as usual: the
// newest check counts as the first failure.
func TestMaintenanceHoldsAlertsAndUptime(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t)
	ch := e.channel("Hook", h.srv.URL, false, true)
	m := e.monitorWith("api", map[string]any{"retries": 2, "channel_ids": []int64{ch}})

	e.checker.answer = answerUp
	e.drain() // pending to up
	e.enterMaintenance(m.ID, "Database upgrade")
	if got := e.status(m.ID); got != StatusMaintenance {
		t.Fatalf("status %s, want maintenance", got)
	}

	e.checker.answer = answerDown
	for range 5 {
		e.now = e.now.Add(time.Minute)
		e.drain()
	}
	e.sendAlerts()
	if got := h.received(); len(got) != 0 {
		t.Fatalf("alerts during maintenance: %v", got)
	}
	if got := e.status(m.ID); got != StatusMaintenance {
		t.Fatalf("status %s during maintenance, want maintenance", got)
	}
	if got := len(e.results(m.ID)); got != 6 {
		t.Errorf("%d results, want 6: the checks go on", got)
	}
	e.buildRollups()
	if st := e.stats(m, "24h"); st.Checks != 1 || !near(st.Uptime, 100) {
		t.Errorf("checks %d uptime %v, want 1 at 100%%: maintenance checks don't count", st.Checks, fmtPtr(st.Uptime))
	}
	if s := e.summary()[0]; !near(s.Uptime24h, 100) {
		t.Errorf("summary uptime %v, want 100", fmtPtr(s.Uptime24h))
	}
	page := e.do(http.MethodGet, path(m, "/results"), nil)
	want(t, page, http.StatusOK)
	if newest := page.body["results"].([]any)[0].(map[string]any); newest["maintenance"] != true || newest["status"] != "down" {
		t.Errorf("newest result %v, want a down maintenance check", newest)
	}

	// Still down at the end: pending with the newest check as one failure,
	// down with the alert on the third failure in a row.
	e.now = e.now.Add(time.Minute)
	e.leaveMaintenance(m.ID)
	if l := e.locations(m.ID)[0]; e.status(m.ID) != StatusPending || l.status != StatusPending || l.failures != 1 {
		t.Fatalf("after maintenance: monitor %s, location %+v; want pending with 1 failure", e.status(m.ID), l)
	}
	for i, wantSent := range []int{0, 1} {
		e.now = e.now.Add(time.Minute)
		e.drain()
		e.sendAlerts()
		if got := len(h.received()); got != wantSent {
			t.Fatalf("check %d after maintenance: %d alerts, want %d", i+1, got, wantSent)
		}
	}
	if body := h.received()[0]; body["event"] != "monitor_down" || body["reason"] != "connection refused" {
		t.Errorf("alert %v, want monitor_down", body)
	}
	wantEvents := []event{
		{StatusPending, StatusUp, ""},
		{StatusUp, StatusMaintenance, "Database upgrade"},
		{StatusMaintenance, StatusPending, "connection refused"},
		{StatusPending, StatusDown, "connection refused"},
	}
	if got := e.events(m.ID); fmt.Sprint(got) != fmt.Sprint(wantEvents) {
		t.Errorf("events %v, want %v", got, wantEvents)
	}
}

// Leaving maintenance, a monitor takes the status of its newest check: up
// when it was up (no alert, as it was never down), down at once when it
// failed and the monitor has no retries.
func TestLeaveMaintenance(t *testing.T) {
	tests := []struct {
		name    string
		retries int
		answer  func(context.Context, string) check.Result
		status  string
		alerts  int
	}{
		{"up", 0, answerUp, StatusUp, 0},
		{"down without retries", 0, answerDown, StatusDown, 1},
		{"down with retries", 1, answerDown, StatusPending, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.signIn()
			h := newHook(t)
			ch := e.channel("Hook", h.srv.URL, false, true)
			m := e.monitorWith("api", map[string]any{"retries": tt.retries, "channel_ids": []int64{ch}})
			e.checker.answer = answerUp
			e.drain()
			e.enterMaintenance(m.ID, "work")
			e.checker.answer = tt.answer
			e.now = e.now.Add(time.Minute)
			e.drain()
			e.leaveMaintenance(m.ID)
			e.sendAlerts()
			if got := e.status(m.ID); got != tt.status {
				t.Errorf("status %s, want %s", got, tt.status)
			}
			if got := len(h.received()); got != tt.alerts {
				t.Errorf("%d alerts, want %d", got, tt.alerts)
			}
		})
	}
}

// A paused monitor stays paused through maintenance, and pausing one in
// maintenance leaves it; leaving changes only monitors in maintenance.
func TestMaintenanceAndPause(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	paused := e.monitorWith("paused", nil)
	running := e.monitorWith("running", nil)
	want(t, e.do(http.MethodPost, path(paused, "/pause"), nil), http.StatusOK)

	e.enterMaintenance(paused.ID, "work")
	e.enterMaintenance(running.ID, "work")
	if got := e.status(paused.ID); got != StatusPaused {
		t.Errorf("paused monitor is %s, want paused", got)
	}
	want(t, e.do(http.MethodPost, path(running, "/pause"), nil), http.StatusOK)
	e.leaveMaintenance(running.ID)
	if got := e.status(running.ID); got != StatusPaused {
		t.Errorf("monitor paused during maintenance is %s, want paused", got)
	}
}
