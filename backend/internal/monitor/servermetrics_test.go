package monitor

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// addAgent adds an agent that hasn't enrolled and returns its location.
func (e *env) addAgent(name string) string {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(),
		`INSERT INTO agents (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return AgentLocation(id)
}

func (e *env) serverMonitor(name, location string) Monitor {
	e.t.Helper()
	return e.create(map[string]any{"name": name, "type": servercheck.Type, "locations": []string{location}})
}

// sample is a server result checked at at, with metrics m.
func sample(t *testing.T, id int64, at time.Time, m servercheck.Metrics) AgentResult {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return AgentResult{MonitorID: id, CheckedAt: at, Status: check.Up, Metrics: raw}
}

// record records results as the agent at location sent them.
func (e *env) record(location string, results ...AgentResult) {
	e.t.Helper()
	agentID, _ := agentOf(location)
	err := e.s.inTx(e.t.Context(), func(q *store.Queries) error {
		_, err := e.s.RecordAgentResults(e.t.Context(), q, agentID, nil, results, e.now)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) serverMetrics(m Monitor, rng string) ServerMetrics {
	e.t.Helper()
	got := e.do(http.MethodGet, path(m, "/server-metrics?range="+rng), nil)
	want(e.t, got, http.StatusOK)
	return decodeAs[ServerMetrics](e.t, got)
}

// The server metrics answer every sample of the last 24 hours, rollups for
// longer ranges, and the newest sample with its disks and interfaces.
func TestServerMetrics(t *testing.T) {
	e := newEnv(t) // now is 2026-12-01 12:00 UTC
	e.signIn()
	loc := e.addAgent("nas")
	m := e.serverMonitor("nas", loc)

	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC) }
	old := e.now.Add(-3 * day)
	e.record(loc,
		sample(t, m.ID, at(10, 0), servercheck.Metrics{
			CPUPercent: 10, MemoryUsedBytes: 1000, MemoryTotalBytes: 4000,
			Disks: []servercheck.Disk{{Mount: "/", FSType: "ext4", UsedBytes: 30, AvailableBytes: 70, TotalBytes: 110}},
			Interfaces: []servercheck.Interface{
				{Name: "eth0", RxBytesPerSecond: 100, TxBytesPerSecond: 10},
				{Name: "wg0", RxBytesPerSecond: 50, TxBytesPerSecond: 5},
			},
		}),
		sample(t, m.ID, at(10, 30), servercheck.Metrics{CPUPercent: 30, MemoryUsedBytes: 2001, MemoryTotalBytes: 4000}),
		sample(t, m.ID, at(11, 0), servercheck.Metrics{
			CPUPercent: 20, Load1: 0.5, Load5: 0.4, Load15: 0.3, MemoryUsedBytes: 3000, MemoryTotalBytes: 4000,
			UptimeSeconds: 3600, OS: "Debian GNU/Linux 12 (bookworm)", Kernel: "6.1.0-18-amd64",
			Disks: []servercheck.Disk{
				{Mount: "/", FSType: "ext4", UsedBytes: 25, AvailableBytes: 75, TotalBytes: 110},
				{Mount: "/data", FSType: "xfs", UsedBytes: 10, AvailableBytes: 30, TotalBytes: 40},
			},
			Interfaces: []servercheck.Interface{{Name: "eth0", RxBytesPerSecond: 10.5, TxBytesPerSecond: 3.25}},
		}),
		sample(t, m.ID, old, servercheck.Metrics{CPUPercent: 50, MemoryUsedBytes: 1, MemoryTotalBytes: 2}),
	)

	raw := e.serverMetrics(m, "24h")
	if raw.Range != "24h" || raw.Resolution != "raw" || len(raw.Series) != 3 {
		t.Fatalf("24h: %+v", raw)
	}
	type point struct {
		at               time.Time
		samples          int32
		cpu, cpuMax, mem float64
		disk             *float64
		rx, tx           float64
	}
	// Averages are compared with room for rounding.
	approx := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	checkSeries := func(name string, got []ServerPoint, points []point) {
		t.Helper()
		if len(got) != len(points) {
			t.Fatalf("%s: %d points, want %d: %+v", name, len(got), len(points), got)
		}
		for i, w := range points {
			g := got[i]
			diskOK := (w.disk == nil) == (g.DiskUsedPercent == nil) && (w.disk == nil || near(g.DiskUsedPercent, *w.disk))
			if !g.At.Equal(w.at) || g.Samples != w.samples || !approx(g.CPUPercent, w.cpu) || g.CPUPercentMax != w.cpuMax ||
				!approx(g.MemoryUsedBytes, w.mem) || !diskOK || !approx(g.NetRxBytesPerSecond, w.rx) || !approx(g.NetTxBytesPerSecond, w.tx) {
				t.Errorf("%s point %d: %+v (disk %v), want %+v (disk %v)", name, i, g, fmtPtr(g.DiskUsedPercent), w, fmtPtr(w.disk))
			}
		}
	}
	pct := func(f float64) *float64 { return &f }
	checkSeries("24h", raw.Series, []point{
		{at(10, 0), 1, 10, 10, 1000, pct(30), 150, 15},
		{at(10, 30), 1, 30, 30, 2001, nil, 0, 0},
		{at(11, 0), 1, 20, 20, 3000, pct(25), 10.5, 3.25},
	})

	l := raw.Latest
	if l == nil || !l.CheckedAt.Equal(at(11, 0)) || l.CPUPercent != 20 || l.Load5 != 0.4 || l.UptimeSeconds != 3600 ||
		l.OS != "Debian GNU/Linux 12 (bookworm)" || l.Kernel != "6.1.0-18-amd64" || len(l.Interfaces) != 1 || len(l.Disks) != 2 {
		t.Fatalf("latest %+v", l)
	}
	if d := l.Disks[1]; d.Mount != "/data" || d.FSType != "xfs" || d.TotalBytes != 40 || d.UsedPercent != 25 {
		t.Errorf("latest disk %+v", d)
	}

	// The rollups come with the next build.
	if week := e.serverMetrics(m, "7d"); len(week.Series) != 0 || week.Latest == nil {
		t.Errorf("7d before the build: %+v", week)
	}
	e.buildRollups()
	week := e.serverMetrics(m, "7d")
	if week.Resolution != PeriodHour {
		t.Errorf("7d resolution %q", week.Resolution)
	}
	checkSeries("7d", week.Series, []point{
		{old, 1, 50, 50, 1, nil, 0, 0},
		{at(10, 0), 2, 20, 30, 1500.5, pct(30), 75, 7.5},
		{at(11, 0), 1, 20, 20, 3000, pct(25), 10.5, 3.25},
	})
	month := e.serverMetrics(m, "30d")
	if month.Resolution != PeriodDay {
		t.Errorf("30d resolution %q", month.Resolution)
	}
	checkSeries("30d", month.Series, []point{
		{old.Truncate(day), 1, 50, 50, 1, nil, 0, 0},
		{at(0, 0), 3, 20, 30, 6001.0 / 3, pct(30), 160.5 / 3, 18.25 / 3},
	})
}

// Only server monitors have server metrics; a bad range is a 400 as for
// the stats.
func TestServerMetricsRequests(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.serverMonitor("nas", e.addAgent("nas"))

	if got := e.serverMetrics(m, ""); got.Range != "24h" || got.Latest != nil || got.Series == nil {
		t.Errorf("default range without samples: %+v", got)
	}
	got := e.do(http.MethodGet, path(m, "/server-metrics?range=1y"), nil)
	want(t, got, http.StatusBadRequest)
	if fields, _ := got.body["fields"].(map[string]any); fields["range"] != "Use 24h, 7d, 30d or 90d." {
		t.Errorf("unknown range: %v", got.body)
	}
	other := e.create(validMonitor())
	got = e.do(http.MethodGet, path(other, "/server-metrics"), nil)
	want(t, got, http.StatusNotFound)
	if got.body["error"] != "This monitor has no server metrics." {
		t.Errorf("another type: %v", got.body)
	}
	want(t, e.do(http.MethodGet, "/api/monitors/999/server-metrics", nil), http.StatusNotFound)
}

// Server samples go after the results' retention, once rolled up, and
// their rollups after the rollups' retention.
func TestServerMetricsRetention(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	loc := e.addAgent("nas")
	m := e.serverMonitor("nas", loc)
	e.record(loc,
		sample(t, m.ID, e.now.Add(-20*day), servercheck.Metrics{CPUPercent: 1}),
		sample(t, m.ID, e.now.Add(-13*day), servercheck.Metrics{CPUPercent: 2}),
		sample(t, m.ID, e.now.Add(-time.Hour), servercheck.Metrics{CPUPercent: 3}),
		sample(t, m.ID, e.now.Add(-100*day), servercheck.Metrics{CPUPercent: 4}),
	)

	// Nothing is rolled up yet, so nothing is pruned.
	if err := e.s.PruneResults(t.Context(), 14); err != nil {
		t.Fatal(err)
	}
	if n := e.count("server_metrics"); n != 4 {
		t.Fatalf("%d samples before the first build, want 4", n)
	}

	e.buildRollups()
	if err := e.s.PruneResults(t.Context(), 14); err != nil {
		t.Fatal(err)
	}
	var oldest time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT min(checked_at) FROM server_metrics").Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if n := e.count("server_metrics"); n != 2 || oldest.Before(e.now.Add(-14*day)) {
		t.Errorf("%d samples left, oldest %v; want the 2 of the last 14 days", n, oldest)
	}
	samples := func() int32 {
		var n int32
		for _, p := range e.serverMetrics(m, "30d").Series {
			n += p.Samples
		}
		return n
	}
	if n := samples(); n != 3 {
		t.Errorf("30d samples %d after pruning, want 3", n)
	}
	e.now = e.now.Add(RollupEvery)
	e.buildRollups()
	if n := samples(); n != 3 {
		t.Errorf("30d samples %d after another build, want 3", n)
	}

	if err := e.s.PruneRollups(t.Context(), 90); err != nil {
		t.Fatal(err)
	}
	var stale int
	err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM server_metric_rollups WHERE bucket_start < $1", e.now.Add(-91*day)).Scan(&stale)
	if err != nil {
		t.Fatal(err)
	}
	if n := e.count("server_metric_rollups"); stale != 0 || n != 6 { // 3 hours and 3 days left
		t.Errorf("%d rollups older than 90 days, %d in all", stale, n)
	}
}

// A server monitor runs on an agent, one per agent, whether it is created
// there or moved there.
func TestServerMonitorLocation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	a, b := e.addAgent("a"), e.addAgent("b")
	refused := func(got answer, msg string) {
		t.Helper()
		want(t, got, http.StatusUnprocessableEntity)
		if fields, _ := got.body["fields"].(map[string]any); fields["locations"] != msg {
			t.Errorf("fields %v, want locations %q", got.body["fields"], msg)
		}
	}
	const onAgent, taken = "Choose one agent: this monitor type checks the server it runs on.", "This agent already has a monitor of this type."

	refused(e.do(http.MethodPost, "/api/monitors", map[string]any{"name": "Master", "type": servercheck.Type}), onAgent)
	refused(e.do(http.MethodPost, "/api/monitors", map[string]any{"name": "Two", "type": servercheck.Type, "locations": []string{a, b}}), onAgent)
	onA := e.serverMonitor("a", a)
	refused(e.do(http.MethodPost, "/api/monitors", map[string]any{"name": "Again", "type": servercheck.Type, "locations": []string{a}}), taken)
	onB := e.serverMonitor("b", b)

	refused(e.do(http.MethodPatch, path(onB, ""), map[string]any{"locations": []string{a}}), taken)
	refused(e.do(http.MethodPatch, path(onA, ""), map[string]any{"locations": []string{LocationMaster}}), onAgent)
	refused(e.do(http.MethodPatch, path(onA, ""), map[string]any{"locations": []string{LocationMaster, a}}), onAgent)
	other := e.create(map[string]any{"name": "Web", "type": "test", "config": map[string]any{"target": "x"}, "locations": []string{a}})
	refused(e.do(http.MethodPatch, path(other, ""), map[string]any{"type": servercheck.Type, "config": map[string]any{}}), taken)

	// A rename is no move: the monitor doesn't take its own place.
	want(t, e.do(http.MethodPatch, path(onA, ""), map[string]any{"name": "a2", "locations": []string{a}}), http.StatusOK)
	want(t, e.do(http.MethodDelete, path(onA, ""), nil), http.StatusNoContent)
	got := e.do(http.MethodPatch, path(onB, ""), map[string]any{"locations": []string{a}})
	want(t, got, http.StatusOK)
	if moved := monitorOf(t, got); !slices.Equal(moved.Locations, []string{a}) {
		t.Errorf("moved to %q, want %q", moved.Locations, a)
	}
}
