package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
)

// switchable is a monitor type whose target the test takes down and up.
type switchable struct{ down atomic.Bool }

func (s *switchable) Validate(json.RawMessage) error { return nil }

func (s *switchable) Check(context.Context, json.RawMessage) check.Result {
	if s.down.Load() {
		return check.Result{Status: check.Down, Message: "connection refused"}
	}
	return check.Result{Status: check.Up}
}

// hook is a webhook channel's receiver: it keeps the events it gets.
type hook struct {
	srv    *httptest.Server
	mu     sync.Mutex
	events []string
}

func newHook(t *testing.T) *hook {
	h := &hook{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var p struct {
			Event string `json:"event"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		h.mu.Lock()
		h.events = append(h.events, p.Event)
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hook) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.events)
}

func (h *hook) count(event notify.Kind) int {
	n := 0
	for _, e := range h.got() {
		if e == string(event) {
			n++
		}
	}
	return n
}

// testGrace is the grace period in these tests: many fake polls long, and
// longer than a check interval, so a change can fall within it.
const testGrace = 1500 * time.Millisecond

// localAlertsConfig is a config whose one monitor alerts through the hook.
func localAlertsConfig(revision string, h *hook, windows ...agentapi.MaintenanceWindow) agentapi.Config {
	if windows == nil {
		windows = []agentapi.MaintenanceWindow{}
	}
	return agentapi.Config{
		Revision: revision,
		Monitors: []agentapi.Monitor{{
			ID: 7, Name: "Intranet", Type: "switchable", Config: json.RawMessage(`{}`), IntervalSeconds: 1, TimeoutSeconds: 1,
		}},
		Maintenance: windows,
		LocalAlerts: &agentapi.LocalAlerts{
			Agent: agentapi.Agent{ID: 3, Name: "Office"},
			Site:  agentapi.Site{Name: "Statusly", Language: "en"},
			Channels: []agentapi.Channel{{
				ID: 5, Name: "Ops", Type: webhook.Type, MonitorIDs: []int64{7},
				Config: json.RawMessage(`{"url":"` + h.srv.URL + `"}`),
			}},
		},
	}
}

func startLocalAgent(t *testing.T, dir string, s *switchable) *agentRun {
	t.Helper()
	checks := check.NewRegistry()
	checks.Register("switchable", s)
	types := notify.NewRegistry()
	types.Register(webhook.Type, webhook.New("test"))
	ctx, cancel := context.WithCancel(t.Context())
	r := &agentRun{cancel: cancel, done: make(chan error, 1)}
	go func() {
		r.done <- Run(ctx, Options{
			StateDir: dir, Version: "test", Checks: checks, Logger: discard, PollWait: 50 * time.Millisecond,
			Notifiers: types, MasterGrace: testGrace,
		})
	}()
	return r
}

// notifiedDowns returns, of the down results the master stored, whether
// each says the agent sent its alert.
func (m *fakeMaster) notifiedDowns() []bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []bool
	prev := "up"
	for _, r := range m.results {
		if r.Status == "down" && prev != "down" {
			out = append(out, r.NotifiedLocally)
		}
		prev = r.Status
	}
	return out
}

// Acceptance: with the master stopped, a monitor going down makes exactly
// one alert, from the agent; the result says so, so the master doesn't
// send it again once it is back.
func TestAlertsLocallyWhileTheMasterIsDown(t *testing.T) {
	tests := []struct {
		name string
		// downFirst takes the monitor down right after the master, inside
		// the grace period, rather than after it.
		downFirst bool
	}{
		{name: "down after the grace period"},
		{name: "down within the grace period", downFirst: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newFakeMaster(t)
			h := newHook(t)
			m.setConfig(localAlertsConfig("r1", h))
			s := &switchable{}
			run := startLocalAgent(t, enrolledDir(t, m.srv.URL), s)
			defer run.stop(t)
			waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })

			m.set(masterDown)
			if tt.downFirst {
				s.down.Store(true)
			}
			waitFor(t, "the master unreachable alert", func() bool { return h.count(notify.MasterUnreachable) == 1 })
			s.down.Store(true)
			waitFor(t, "the down alert", func() bool { return h.count(notify.MonitorDown) == 1 })

			m.set(masterUp)
			waitFor(t, "the master reachable alert", func() bool { return h.count(notify.MasterReachable) == 1 })
			waitFor(t, "the down result at the master", func() bool { return len(m.notifiedDowns()) == 1 })
			if downs := m.notifiedDowns(); !downs[0] {
				t.Errorf("the down result reached the master without notified_locally")
			}
			time.Sleep(2 * testGrace)
			if got := h.got(); len(got) != 3 {
				t.Errorf("alerts %v, want unreachable, down and reachable once each", got)
			}
		})
	}
}

// While the master answers, the agent sends nothing itself: the master
// gets the change unmarked and sends its alert.
func TestNoLocalAlertsWhileTheMasterAnswers(t *testing.T) {
	m := newFakeMaster(t)
	h := newHook(t)
	m.setConfig(localAlertsConfig("r1", h))
	s := &switchable{}
	run := startLocalAgent(t, enrolledDir(t, m.srv.URL), s)
	defer run.stop(t)
	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })

	s.down.Store(true)
	waitFor(t, "the down result at the master", func() bool { return len(m.notifiedDowns()) == 1 })
	time.Sleep(2 * testGrace)
	if downs := m.notifiedDowns(); downs[0] {
		t.Error("the down result says the agent sent its alert")
	}
	if got := h.got(); len(got) != 0 {
		t.Errorf("alerts %v while the master answers, want none", got)
	}
}

// A monitor in a maintenance window sends no alert of its own.
func TestNoLocalAlertsInMaintenance(t *testing.T) {
	m := newFakeMaster(t)
	h := newHook(t)
	now := time.Now().UTC()
	m.setConfig(localAlertsConfig("r1", h, agentapi.MaintenanceWindow{
		ID: 1, Title: "Upgrade", Recurrence: "once", StartsAt: now.Add(-time.Hour).Format(wallLayout),
		DurationMinutes: 120, Weekdays: []int32{}, TimeZone: "UTC", MonitorIDs: []int64{7},
	}))
	s := &switchable{}
	run := startLocalAgent(t, enrolledDir(t, m.srv.URL), s)
	defer run.stop(t)
	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })

	m.set(masterDown)
	waitFor(t, "the master unreachable alert", func() bool { return h.count(notify.MasterUnreachable) == 1 })
	s.down.Store(true)
	time.Sleep(3 * time.Second) // a few checks
	if n := h.count(notify.MonitorDown); n != 0 {
		t.Errorf("%d down alerts during maintenance, want none", n)
	}
}

// Acceptance: turning local alerts off removes the channels' secrets from
// the agent at its next sync.
func TestLocalAlertsOffRemovesThem(t *testing.T) {
	m := newFakeMaster(t)
	h := newHook(t)
	m.setConfig(localAlertsConfig("r1", h))
	dir := enrolledDir(t, m.srv.URL)
	run := startLocalAgent(t, dir, &switchable{})
	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })
	off := localAlertsConfig("r2", h)
	off.LocalAlerts = nil
	m.setConfig(off)
	stored := len(m.messages())
	// Results after the change come from a run that has the new config.
	waitFor(t, "results after the change", func() bool { return len(m.messages()) >= stored+2 })
	run.stop(t)

	cred, err := loadCredential(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := buffer.Open(filepath.Join(dir, bufferFile), buffer.Limits{}, discard)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	cfg, ok, err := b.Config(cred.AgentID, localAlertsKey(cred))
	if err != nil || !ok || cfg.Revision != "r2" || cfg.LocalAlerts != nil {
		t.Errorf("kept config %+v %v %v, want r2 without local alerts", cfg, ok, err)
	}
}

// The agent sees only its own location: the alert of a monitor that also
// runs from elsewhere says so, and that of a monitor it alone runs doesn't.
func TestLocalAlertSeenFrom(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		locations int32
		want      string
	}{{1, ""}, {3, "agent-ams"}} {
		m := agentapi.Monitor{ID: 7, Name: "API", Locations: tt.locations}
		down, ok := monitorEvent(m, "agent-ams", state.Up, state.Down, at, "timeout", time.Time{})
		if !ok || down.Kind != notify.MonitorDown || down.SeenFrom != tt.want {
			t.Errorf("%d locations: down %+v, want seen from %q", tt.locations, down, tt.want)
		}
		up, ok := monitorEvent(m, "agent-ams", state.Down, state.Up, at.Add(time.Minute), "", at)
		if !ok || up.Kind != notify.MonitorUp || up.SeenFrom != tt.want || up.DowntimeSeconds != 60 {
			t.Errorf("%d locations: up %+v, want seen from %q", tt.locations, up, tt.want)
		}
	}
}
