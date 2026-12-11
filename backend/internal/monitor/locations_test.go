package monitor

import (
	"context"
	"crypto/sha256"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// onlineAgent adds an enrolled, online agent and returns its id and
// location.
func (e *env) onlineAgent(name string) (int64, string) {
	e.t.Helper()
	credential := sha256.Sum256([]byte(name))
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `
		INSERT INTO agents (name, status, credential_hash, enrolled_at, last_seen_at, created_at, updated_at)
		VALUES ($1, 'online', $2, $3, $3, $3, $3) RETURNING id`, name, credential[:], e.now).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id, AgentLocation(id)
}

// agentResult records one result of an agent at e's clock.
func (e *env) agentResult(agentID, monitorID int64, status check.Status, message string) {
	e.t.Helper()
	latency := int32(40)
	err := pgx.BeginFunc(e.t.Context(), e.pool, func(tx pgx.Tx) error {
		_, err := e.s.RecordAgentResults(e.t.Context(), store.New(tx), agentID, nil, []AgentResult{
			{MonitorID: monitorID, CheckedAt: e.now, Status: status, LatencyMs: &latency, Message: message},
		}, e.now)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) locationStates(m Monitor) []LocationState {
	e.t.Helper()
	got := e.do(http.MethodGet, path(m, "/locations"), nil)
	want(e.t, got, http.StatusOK)
	return decodeAs[struct {
		Locations []LocationState `json:"locations"`
	}](e.t, got).Locations
}

// A monitor checked from 3 locations with the quorum rule stays up, as
// degraded and without an alert, while 1 location fails, and goes down,
// naming the locations, once 2 fail. Uptime counts the monitor as a whole.
func TestQuorumOfThreeLocations(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t)
	ch := e.channel("Hook", h.srv.URL, false, true)
	ams, amsLoc := e.onlineAgent("agent-ams")
	fra, fraLoc := e.onlineAgent("agent-fra")
	m := e.monitorWith("api", map[string]any{
		"channel_ids": []int64{ch}, "locations": []string{fraLoc, LocationMaster, amsLoc},
	})
	if !slices.Equal(m.Locations, []string{LocationMaster, amsLoc, fraLoc}) || m.Confirmation != string(DefaultConfirmation) {
		t.Fatalf("locations %q, confirmation %q", m.Locations, m.Confirmation)
	}

	e.checker.answer = func(context.Context, string) check.Result { return check.Result{Status: check.Up} }
	steps := []struct {
		name   string
		agent  int64
		status check.Status
		want   string
		alerts int
	}{
		{"master up", 0, check.Up, StatusUp, 0},
		{"ams up", ams, check.Up, StatusUp, 0},
		{"fra up", fra, check.Up, StatusUp, 0},
		{"1 of 3 down", ams, check.Down, StatusDegraded, 0},
		{"2 of 3 down", fra, check.Down, StatusDown, 1},
		{"back to 1 of 3", fra, check.Up, StatusDegraded, 2},
		{"all up", ams, check.Up, StatusUp, 2},
	}
	for _, st := range steps {
		e.now = e.now.Add(time.Minute)
		if st.agent == 0 {
			e.drain()
		} else {
			e.agentResult(st.agent, m.ID, st.status, "connection refused")
		}
		e.sendAlerts()
		if s := e.status(m.ID); s != st.want {
			t.Fatalf("%s: status %s, want %s", st.name, s, st.want)
		}
		if n := len(h.received()); n != st.alerts {
			t.Fatalf("%s: %d alerts, want %d", st.name, n, st.alerts)
		}
	}
	bodies := h.received()
	if msg := bodies[0]["message"]; msg != "api is down from 2 of 3 locations (agent-ams, agent-fra): connection refused" {
		t.Errorf("down message %q", msg)
	}
	if bodies[1]["event"] != "monitor_up" {
		t.Errorf("second alert %v, want monitor_up", bodies[1]["event"])
	}

	states := e.locationStates(m)
	if len(states) != 3 || states[0].Location != LocationMaster || states[1].Location != amsLoc || states[2].Location != fraLoc {
		t.Fatalf("locations %+v", states)
	}
	for _, s := range states {
		if s.Status != StatusUp || !s.Counts || s.LastCheck == nil || s.LastCheck.Status != StatusUp {
			t.Errorf("location %+v", s)
		}
	}

	// 7 results, and the monitor counted as down at one of them.
	e.buildRollups()
	st := e.stats(m, "24h")
	if st.Checks != 7 || st.Up != 6 {
		t.Errorf("stats: %d checks, %d up; want 7 and 6", st.Checks, st.Up)
	}
	if len(st.Locations) != 3 || st.Locations[0].Location != LocationMaster || st.Locations[1].Location != amsLoc ||
		len(st.Locations[1].Series) != 3 {
		t.Errorf("latency per location %+v", st.Locations)
	}
}

// An offline agent's location doesn't count toward the rule: with it
// gone, the quorum of the other two decides; back online, it counts again.
func TestOfflineLocationDoesNotCount(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	ams, amsLoc := e.onlineAgent("agent-ams")
	fra, fraLoc := e.onlineAgent("agent-fra")
	m := e.monitorWith("api", map[string]any{"locations": []string{LocationMaster, amsLoc, fraLoc}})
	e.checker.answer = func(context.Context, string) check.Result { return check.Result{Status: check.Down} }
	e.drain()
	e.agentResult(ams, m.ID, check.Up, "")
	e.agentResult(fra, m.ID, check.Up, "")
	if s := e.status(m.ID); s != StatusDegraded {
		t.Fatalf("status %s, want degraded", s)
	}

	offline := func(agentID int64) {
		t.Helper()
		err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), `UPDATE agents SET status = 'offline' WHERE id = $1`, agentID); err != nil {
				return err
			}
			_, err := AgentOffline(t.Context(), store.New(tx), agentID, e.now, "The agent is offline.")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Master down and ams up: 1 of 2 is no quorum.
	offline(fra)
	if s := e.status(m.ID); s != StatusDegraded {
		t.Errorf("fra offline: status %s, want degraded", s)
	}
	// Only the master counts now, and it is down.
	offline(ams)
	if s := e.status(m.ID); s != StatusDown {
		t.Errorf("both agents offline: status %s, want down", s)
	}
	if states := e.locationStates(m); states[1].Counts || states[2].Counts || !states[0].Counts {
		t.Errorf("locations %+v", states)
	}

	// Back online, ams counts again, though pending: 1 of 2 down.
	err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `UPDATE agents SET status = 'online' WHERE id = $1`, ams); err != nil {
			return err
		}
		return AgentOnline(t.Context(), store.New(tx), ams, e.now)
	})
	if err != nil {
		t.Fatal(err)
	}
	if s := e.status(m.ID); s != StatusDegraded {
		t.Errorf("ams online again: status %s, want degraded", s)
	}
}

// The rule can be changed on its own, and the status follows at once.
func TestChangeConfirmation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	ams, amsLoc := e.onlineAgent("agent-ams")
	m := e.monitorWith("api", map[string]any{"locations": []string{LocationMaster, amsLoc}, "confirmation": "all"})
	e.checker.answer = func(context.Context, string) check.Result { return check.Result{Status: check.Up} }
	e.drain()
	e.agentResult(ams, m.ID, check.Down, "timeout")
	if s := e.status(m.ID); s != StatusDegraded {
		t.Fatalf("status %s, want degraded", s)
	}
	got := e.do(http.MethodPatch, path(m, ""), map[string]any{"confirmation": "any"})
	want(t, got, http.StatusOK)
	if after := monitorOf(t, got); after.Confirmation != "any" || after.Status != StatusDown {
		t.Errorf("after the change: confirmation %q, status %q", after.Confirmation, after.Status)
	}
}

// Removing a location deletes its schedule but keeps its past results;
// adding one starts it over, pending, while the others keep their state.
func TestChangeLocations(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	ams, amsLoc := e.onlineAgent("agent-ams")
	_, fraLoc := e.onlineAgent("agent-fra")
	m := e.monitorWith("api", map[string]any{"locations": []string{LocationMaster, amsLoc}})
	e.checker.answer = func(context.Context, string) check.Result { return check.Result{Status: check.Up} }
	e.drain()
	e.agentResult(ams, m.ID, check.Up, "")

	e.now = e.now.Add(time.Minute)
	got := e.do(http.MethodPatch, path(m, ""), map[string]any{"locations": []string{LocationMaster, fraLoc}})
	want(t, got, http.StatusOK)
	if after := monitorOf(t, got); !slices.Equal(after.Locations, []string{LocationMaster, fraLoc}) || after.Status != StatusUp {
		t.Errorf("after the change: locations %q, status %q", after.Locations, after.Status)
	}
	locs := e.locations(m.ID)
	if len(locs) != 2 {
		t.Fatalf("locations %+v", locs)
	}
	for _, l := range locs {
		switch l.location {
		case LocationMaster:
			if l.status != StatusUp {
				t.Errorf("master %+v, want it kept up", l)
			}
		case fraLoc:
			if l.status != StatusPending || !l.nextRunAt.Equal(e.now) {
				t.Errorf("fra %+v, want pending and due now", l)
			}
		default:
			t.Errorf("location %+v left", l)
		}
	}
	monitors, err := e.s.AgentMonitors(t.Context(), ams)
	if err != nil || len(monitors) != 0 {
		t.Errorf("ams still runs %v (%v)", monitors, err)
	}

	// ams's result stays, and the location filter finds it.
	got = e.do(http.MethodGet, path(m, "/results?location="+amsLoc), nil)
	want(t, got, http.StatusOK)
	if results, _ := got.body["results"].([]any); len(results) != 1 || results[0].(map[string]any)["source"] != amsLoc {
		t.Errorf("ams results %v", got.body["results"])
	}
	got = e.do(http.MethodGet, path(m, "/results"), nil)
	if results, _ := got.body["results"].([]any); len(results) != 2 {
		t.Errorf("all results %v, want 2", got.body["results"])
	}
	got = e.do(http.MethodGet, path(m, "/results?location="+strconv.Quote("nowhere")), nil)
	if results, _ := got.body["results"].([]any); len(results) != 0 {
		t.Errorf("results of an unknown location %v", got.body["results"])
	}
}
