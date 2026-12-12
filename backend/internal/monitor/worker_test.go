package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// worker returns a check engine for e that runs limit checks at once.
func (e *env) worker(limit int) *Worker {
	w := e.s.Worker(func() int { return limit })
	w.grace = 200 * time.Millisecond
	return w
}

// drain runs every due check once with e's clock.
func (e *env) drain() {
	e.t.Helper()
	if err := e.worker(32).drain(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) monitorWith(target string, fields map[string]any) Monitor {
	e.t.Helper()
	body := validMonitor()
	body["name"] = target
	body["config"] = map[string]any{"target": target}
	for k, v := range fields {
		body[k] = v
	}
	return e.create(body)
}

type result struct {
	status  string
	message string
}

func (e *env) results(id int64) []result {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT status, message FROM check_results WHERE monitor_id = $1 ORDER BY id`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []result
	for rows.Next() {
		var r result
		if err := rows.Scan(&r.status, &r.message); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

type event struct{ from, to, message string }

func (e *env) events(id int64) []event {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT from_status, to_status, message FROM monitor_events WHERE monitor_id = $1 ORDER BY id`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []event
	for rows.Next() {
		var ev event
		if err := rows.Scan(&ev.from, &ev.to, &ev.message); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func (e *env) status(id int64) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT status FROM monitors WHERE id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// A due monitor is checked once, even with two backends claiming at once.
func TestTwoBackendsCheckOnce(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	var mu sync.Mutex
	calls := map[string]int{}
	e.checker.answer = func(_ context.Context, target string) check.Result {
		mu.Lock()
		calls[target]++
		mu.Unlock()
		time.Sleep(10 * time.Millisecond) // overlap the backends' claims
		return check.Result{Status: check.Up}
	}
	var monitors []Monitor
	for i := range 12 {
		monitors = append(monitors, e.monitorWith(fmt.Sprint("target-", i), nil))
	}

	// A second backend: its own service on the same database.
	other := New(e.pool, e.s.checks, e.s.box, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	other.now = e.s.now
	backends := []*Worker{e.worker(3), other.Worker(func() int { return 3 })}
	run := func() {
		var wg sync.WaitGroup
		for _, w := range backends {
			wg.Go(func() {
				if err := w.drain(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	run()
	run() // nothing is due any more
	for _, m := range monitors {
		target := m.Name
		if calls[target] != 1 {
			t.Errorf("%s checked %d times", target, calls[target])
		}
		if r := e.results(m.ID); len(r) != 1 || r[0].status != "up" {
			t.Errorf("%s results %v", target, r)
		}
		if l := e.locations(m.ID); !l[0].nextRunAt.Equal(e.now.Add(time.Minute)) || l[0].status != "up" {
			t.Errorf("%s location %+v", target, l[0])
		}
	}
}

// retries = 2 goes down on the third failure in a row; one success brings
// the monitor back up.
func TestRetries(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.monitorWith("flaky", map[string]any{"retries": 2})
	down := func(context.Context, string) check.Result {
		return check.Result{Status: check.Down, Message: "connection refused"}
	}
	up := func(context.Context, string) check.Result { return check.Result{Status: check.Up} }

	steps := []struct {
		answer   func(context.Context, string) check.Result
		status   string // the monitor's
		failures int32
	}{
		{down, StatusPending, 1},
		{down, StatusPending, 2},
		{down, StatusDown, 3},
		{down, StatusDown, 4},
		{up, StatusUp, 0},
		{down, StatusUp, 1},
		{up, StatusUp, 0},
	}
	for i, st := range steps {
		e.checker.answer = st.answer
		e.drain()
		l := e.locations(m.ID)[0]
		if got := e.status(m.ID); got != st.status || l.status != st.status || l.failures != st.failures {
			t.Fatalf("step %d: monitor %s, location %s with %d failures; want %s with %d", i+1, got, l.status, l.failures, st.status, st.failures)
		}
		e.now = e.now.Add(time.Minute)
	}
	if got := len(e.results(m.ID)); got != len(steps) {
		t.Errorf("%d results, want %d", got, len(steps))
	}
	want := []event{{StatusPending, StatusDown, "connection refused"}, {StatusDown, StatusUp, ""}}
	if got := e.events(m.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events %v, want %v", got, want)
	}
}

// A backend that dies after claiming a check delays it by one interval:
// the claim moved next_run_at, and nobody else takes it before then.
func TestCrashDelaysOneInterval(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.monitorWith("target", nil)
	rows, err := e.s.q.ClaimDueChecks(t.Context(), store.ClaimDueChecksParams{Now: e.now, Location: LocationMaster, MaxChecks: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("claim: %v, %v", rows, err)
	}
	// The backend is gone; another runs just before and at the interval.
	e.now = e.now.Add(time.Minute - time.Second)
	e.drain()
	if r := e.results(m.ID); len(r) != 0 {
		t.Fatalf("checked before the interval: %v", r)
	}
	e.now = e.now.Add(time.Second)
	e.drain()
	if r := e.results(m.ID); len(r) != 1 {
		t.Fatalf("results %v, want one", r)
	}
}

// A crashing checker and an unknown type are down; the worker goes on.
func TestBrokenChecks(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.checker.answer = func(_ context.Context, target string) check.Result {
		if target == "crash" {
			panic("boom")
		}
		return check.Result{Status: check.Up}
	}
	crash := e.monitorWith("crash", nil)
	gone := e.monitorWith("gone", nil)
	fine := e.monitorWith("fine", nil)
	if _, err := e.pool.Exec(t.Context(), `UPDATE monitors SET type = 'gone' WHERE id = $1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	for _, c := range []struct {
		m    Monitor
		want result
	}{
		{crash, result{"down", "the check crashed: boom"}},
		{gone, result{"down", `unknown monitor type "gone"`}},
		{fine, result{"up", ""}},
	} {
		if r := e.results(c.m.ID); len(r) != 1 || r[0] != c.want {
			t.Errorf("%s: results %v, want %v", c.m.Name, r, c.want)
		}
	}
}

// Paused monitors aren't claimed, and a check that ends after its monitor
// was paused or deleted keeps nothing.
func TestPausedAndDeletedMonitors(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	paused := e.monitorWith("paused", nil)
	want(t, e.do(http.MethodPost, path(paused, "/pause"), nil), http.StatusOK)
	pausedMid := e.monitorWith("paused-mid-check", nil)
	deletedMid := e.monitorWith("deleted-mid-check", nil)
	var checked sync.Map
	e.checker.answer = func(ctx context.Context, target string) check.Result {
		checked.Store(target, true)
		switch target {
		case pausedMid.Name:
			if _, err := e.s.pause(ctx, pausedMid.ID); err != nil {
				t.Error(err)
			}
		case deletedMid.Name:
			if err := e.s.remove(ctx, deletedMid.ID); err != nil {
				t.Error(err)
			}
		}
		return check.Result{Status: check.Down}
	}
	e.drain()
	if _, ok := checked.Load(paused.Name); ok {
		t.Error("a paused monitor was checked")
	}
	if r := e.results(pausedMid.ID); len(r) != 0 || e.status(pausedMid.ID) != StatusPaused {
		t.Errorf("paused mid-check: results %v, status %s", r, e.status(pausedMid.ID))
	}
	if l := e.locations(pausedMid.ID)[0]; l.status != StatusPending || l.failures != 0 {
		t.Errorf("paused mid-check: location %+v", l)
	}
	if r := e.results(deletedMid.ID); len(r) != 0 {
		t.Errorf("deleted mid-check: results %v", r)
	}
}

// Run wakes on NOTIFY monitors_changed, checks the new monitor and
// announces the result and the status change.
func TestRunWakesAndNotifies(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.s.now = time.Now
	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "LISTEN check_result; LISTEN monitor_state"); err != nil {
		t.Fatal(err)
	}

	e.checker.answer = func(context.Context, string) check.Result {
		return check.Result{Status: check.Up, Latency: 42 * time.Millisecond}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.worker(32).Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond) // idle: sleeping up to queue.MaxIdle

	m := e.monitorWith("target", nil)

	got := map[string]map[string]any{}
	wctx, wcancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer wcancel()
	for len(got) < 2 {
		n, err := conn.Conn().WaitForNotification(wctx)
		if err != nil {
			t.Fatalf("notifications so far %v: %v", got, err)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(n.Payload), &payload); err != nil {
			t.Fatalf("%s payload %q: %v", n.Channel, n.Payload, err)
		}
		got[n.Channel] = payload
	}
	id := float64(m.ID)
	if r := got["check_result"]; r["monitor_id"] != id || r["location"] != "master" || r["status"] != "up" ||
		r["latency_ms"] != float64(42) || r["checked_at"] == nil {
		t.Errorf("check_result %v", r)
	}
	if s := got["monitor_state"]; s["monitor_id"] != id || s["from"] != "pending" || s["to"] != "up" || s["at"] == nil {
		t.Errorf("monitor_state %v", s)
	}
}

// On shutdown the worker claims nothing more; a check that finishes within
// the grace is recorded, one cut off after it is not.
func TestShutdown(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	quick := e.monitorWith("quick", nil)
	stuck := e.monitorWith("stuck", nil)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	e.checker.answer = func(ctx context.Context, target string) check.Result {
		started <- struct{}{}
		if target == quick.Name {
			<-release
			return check.Result{Status: check.Up}
		}
		<-ctx.Done()
		return check.Result{Status: check.Down, Message: ctx.Err().Error()}
	}

	w := e.worker(32)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	<-started
	<-started
	begin := time.Now()
	cancel()
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't return after its grace")
	}
	if waited := time.Since(begin); waited < w.grace {
		t.Errorf("returned after %v, before the grace of %v", waited, w.grace)
	}
	if r := e.results(quick.ID); len(r) != 1 || r[0].status != "up" {
		t.Errorf("quick: results %v", r)
	}
	if r := e.results(stuck.ID); len(r) != 0 {
		t.Errorf("stuck: results %v, want none", r)
	}
	if l := e.locations(stuck.ID)[0]; !l.nextRunAt.Equal(e.now.Add(time.Minute)) || l.failures != 0 {
		t.Errorf("stuck: location %+v", l)
	}
}

// An agent-only monitor can't be put on the master. One that lands there
// anyway, because its agent was revoked, isn't checked there, since that
// would check the wrong server: it is down until it moves to an agent.
func TestAgentOnlyMonitor(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	e.host.answer = func(context.Context, string) check.Result {
		t.Error("the master ran an agent-only check")
		return check.Result{Status: check.Up}
	}
	var agentID int64
	if err := e.pool.QueryRow(t.Context(),
		`INSERT INTO agents (name, created_at, updated_at) VALUES ('Office', now(), now()) RETURNING id`).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	body := validMonitor()
	body["type"] = "host"
	got := e.do(http.MethodPost, "/api/monitors", body)
	want(t, got, http.StatusUnprocessableEntity)
	if fields, _ := got.body["fields"].(map[string]any); fields["locations"] == nil {
		t.Errorf("on the master: fields %v, want locations", got.body["fields"])
	}

	body["locations"] = []string{AgentLocation(agentID)}
	m := e.create(body)
	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"locations": []string{LocationMaster}})
	want(t, got, http.StatusUnprocessableEntity)

	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		return MoveAgentMonitors(t.Context(), store.New(tx), agentID, e.now, "The agent was revoked.")
	}); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if r := e.results(m.ID); len(r) != 1 || r[0] != (result{"down", agentOnlyMessage}) {
		t.Errorf("results %v, want one down with %q", r, agentOnlyMessage)
	}
}

// While the instance moves, the check engine claims nothing; the checks
// run once the move is cancelled.
func TestPausedWorkerChecksNothing(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.monitorWith("paused", nil)
	e.checker.answer = func(context.Context, string) check.Result { return check.Result{Status: check.Up} }

	paused := true
	w := e.worker(32).PauseWhile(func() bool { return paused })
	if err := w.drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := len(e.results(m.ID)); got != 0 {
		t.Fatalf("%d results while paused, want 0", got)
	}
	paused = false
	if err := w.drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := len(e.results(m.ID)); got != 1 {
		t.Errorf("%d results after the pause, want 1", got)
	}
}
