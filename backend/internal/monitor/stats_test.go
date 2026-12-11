package monitor

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// seed records one result for a monitor, as the check engine would.
// latency < 0 records none.
func (e *env) seed(id int64, at time.Time, status string, latency int32) {
	e.t.Helper()
	var ms *int32
	if latency >= 0 {
		ms = &latency
	}
	err := store.New(e.pool).InsertCheckResult(e.t.Context(), store.InsertCheckResultParams{
		MonitorID: id, CheckedAt: at, Status: status, LatencyMs: ms, Source: LocationMaster, MonitorDown: status == StatusDown,
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) buildRollups() {
	e.t.Helper()
	if err := e.s.BuildRollups(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) stats(m Monitor, rng string) Stats {
	e.t.Helper()
	got := e.do(http.MethodGet, path(m, "/stats?range="+rng), nil)
	want(e.t, got, http.StatusOK)
	raw, _ := json.Marshal(got.body)
	var st Stats
	if err := json.Unmarshal(raw, &st); err != nil {
		e.t.Fatalf("stats %s: %v", raw, err)
	}
	return st
}

func (e *env) summary() []Summary {
	e.t.Helper()
	got := e.do(http.MethodGet, "/api/monitors/summary", nil)
	want(e.t, got, http.StatusOK)
	raw, _ := json.Marshal(got.body["monitors"])
	var summary []Summary
	if err := json.Unmarshal(raw, &summary); err != nil {
		e.t.Fatalf("summary %s: %v", raw, err)
	}
	return summary
}

// checkBar fails unless bar has the 24 hours up to the one holding now,
// with the checks and up of want, by hour, and none in the other hours.
func checkBar(t *testing.T, bar []Bar, now time.Time, want map[time.Time][2]int32) {
	t.Helper()
	if len(bar) != 24 {
		t.Fatalf("%d hours in the bar, want 24: %+v", len(bar), bar)
	}
	from := now.Truncate(time.Hour).Add(-23 * time.Hour)
	for i, b := range bar {
		w := want[from.Add(time.Duration(i)*time.Hour)]
		if !b.At.Equal(from.Add(time.Duration(i)*time.Hour)) || b.Checks != w[0] || b.Up != w[1] {
			t.Errorf("hour %d is %+v, want %d checks and %d up at %v", i, b, w[0], w[1], from.Add(time.Duration(i)*time.Hour))
		}
	}
}

func (e *env) count(table string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func near(got *float64, want float64) bool {
	return got != nil && math.Abs(*got-want) < 1e-9
}

func fmtPtr(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// The stats of every range add up the checks in it by hand: up checks as a
// share of all checks, and the average of the measured latencies.
func TestStatsMatchHandComputed(t *testing.T) {
	e := newEnv(t) // now is 2026-12-01 12:00 UTC
	e.signIn()
	m := e.monitorWith("seeded", nil)
	at := func(month time.Month, d, h, mi int) time.Time {
		return time.Date(2026, month, d, h, mi, 0, 0, time.UTC)
	}

	// This hour: 3 of 4 up.
	e.seed(m.ID, at(12, 1, 11, 10), "up", 100)
	e.seed(m.ID, at(12, 1, 11, 20), "up", 200)
	e.seed(m.ID, at(12, 1, 11, 30), "down", 300)
	e.seed(m.ID, at(12, 1, 11, 40), "up", 400)
	// Yesterday, inside the last 24 hours: 1 of 2 up, one without latency.
	e.seed(m.ID, at(11, 30, 13, 5), "up", 50)
	e.seed(m.ID, at(11, 30, 13, 15), "down", -1)
	// Yesterday before noon, and 6 days ago: in 7d, not in 24h.
	e.seed(m.ID, at(11, 30, 11, 30), "up", 10)
	e.seed(m.ID, at(11, 25, 8, 0), "down", 1000)
	// 21 days ago: in 30d. 77 days ago: in 90d only.
	e.seed(m.ID, at(11, 10, 9, 0), "up", 20)
	e.seed(m.ID, at(9, 15, 9, 0), "down", 30)
	// Before the 90 days: in no range.
	e.seed(m.ID, at(8, 1, 9, 0), "up", 40)
	e.buildRollups()

	tests := []struct {
		rng          string
		from         time.Time
		resolution   string
		checks, up   int64
		uptime       float64
		latencyAvgMs float64
		points       int
	}{
		{"24h", at(11, 30, 12, 0), "raw", 6, 4, 100 * 4.0 / 6, (100 + 200 + 300 + 400 + 50) / 5.0, 6},
		{"7d", at(11, 24, 12, 0), "hour", 8, 5, 100 * 5.0 / 8, (1050 + 10 + 1000) / 7.0, 4},
		{"30d", at(11, 1, 0, 0), "day", 9, 6, 100 * 6.0 / 9, (2060 + 20) / 8.0, 4},
		{"90d", at(9, 2, 0, 0), "day", 10, 6, 60, (2080 + 30) / 9.0, 5},
	}
	for _, tt := range tests {
		t.Run(tt.rng, func(t *testing.T) {
			st := e.stats(m, tt.rng)
			if st.Range != tt.rng || !st.From.Equal(tt.from) || !st.To.Equal(e.now) || st.Resolution != tt.resolution {
				t.Errorf("range %q from %v to %v resolution %q", st.Range, st.From, st.To, st.Resolution)
			}
			if st.Checks != tt.checks || st.Up != tt.up || !near(st.Uptime, tt.uptime) {
				t.Errorf("checks %d up %d uptime %v, want %d %d %v", st.Checks, st.Up, fmtPtr(st.Uptime), tt.checks, tt.up, tt.uptime)
			}
			if !near(st.LatencyAvgMs, tt.latencyAvgMs) {
				t.Errorf("latency avg %v, want %v", fmtPtr(st.LatencyAvgMs), tt.latencyAvgMs)
			}
			if len(st.Series) != tt.points {
				t.Errorf("%d points, want %d: %+v", len(st.Series), tt.points, st.Series)
			}
		})
	}

	// An hourly bucket holds its checks and their latencies.
	st := e.stats(m, "7d")
	last := st.Series[len(st.Series)-1]
	if !last.At.Equal(at(12, 1, 11, 0)) || last.Checks != 4 || last.Up != 3 || !near(last.LatencyAvgMs, 250) ||
		*last.LatencyMinMs != 100 || *last.LatencyMaxMs != 400 || !near(last.LatencyP95Ms, 385) {
		t.Errorf("last hour %+v", last)
	}
	// A raw point is one result.
	st = e.stats(m, "24h")
	if p := st.Series[1]; !p.At.Equal(at(11, 30, 13, 15)) || p.Checks != 1 || p.Up != 0 || p.LatencyAvgMs != nil {
		t.Errorf("raw point %+v", p)
	}

	// The summary shows the same uptime as the stats of 24h and 30d, the
	// newest result, and the checks of each of the last 24 hours.
	other := e.monitorWith("unchecked", nil)
	summary := e.summary()
	if len(summary) != 2 {
		t.Fatalf("summary %+v", summary)
	}
	s := summary[0] // by name: "seeded", then "unchecked"
	if s.ID != m.ID || s.Status != StatusPending || !near(s.Uptime24h, 100*4.0/6) || !near(s.Uptime30d, 100*6.0/9) {
		t.Errorf("summary %+v", s)
	}
	if l := s.LastCheck; l == nil || !l.CheckedAt.Equal(at(12, 1, 11, 40)) || l.Status != "up" || l.LatencyMs == nil || *l.LatencyMs != 400 {
		t.Errorf("last check %+v, want the up one at 11:40", l)
	}
	// 11:00 yesterday is just before the bar's first hour.
	checkBar(t, s.UptimeBar, e.now, map[time.Time][2]int32{
		at(11, 30, 13, 0): {2, 1},
		at(12, 1, 11, 0):  {4, 3},
	})
	if s := summary[1]; s.ID != other.ID || s.Uptime24h != nil || s.Uptime30d != nil || s.LastCheck != nil {
		t.Errorf("unchecked monitor %+v", s)
	}
	checkBar(t, summary[1].UptimeBar, e.now, nil)
}

// The summary's last check is read from the results, so it shows a check
// before the rollups do; the bar waits for the next build.
func TestSummaryLastCheckIsLive(t *testing.T) {
	e := newEnv(t) // 12:00
	e.signIn()
	m := e.monitorWith("live", nil)
	if s := e.summary()[0]; s.LastCheck != nil || len(s.UptimeBar) != 24 {
		t.Errorf("before any result: %+v", s)
	}
	e.now = e.now.Add(30 * time.Minute)
	e.seed(m.ID, e.now.Add(-20*time.Minute), "up", 10)
	e.buildRollups()

	at := e.now.Add(-time.Minute)
	err := store.New(e.pool).InsertCheckResult(t.Context(), store.InsertCheckResultParams{
		MonitorID: m.ID, CheckedAt: at, Status: "down", Message: "connection refused", Source: LocationMaster, MonitorDown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := e.summary()[0]
	if l := s.LastCheck; l == nil || !l.CheckedAt.Equal(at) || l.Status != "down" || l.LatencyMs != nil || l.Message != "connection refused" {
		t.Errorf("last check %+v, want the down one", l)
	}
	twelve := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	checkBar(t, s.UptimeBar, e.now, map[time.Time][2]int32{twelve: {1, 1}})

	e.buildRollups()
	checkBar(t, e.summary()[0].UptimeBar, e.now, map[time.Time][2]int32{twelve: {2, 1}})
}

// Paused time has no checks, so it counts as neither up nor down.
func TestStatsSkipPausedTime(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.monitorWith("paused", nil)
	e.drain()
	want(t, e.do(http.MethodPost, path(m, "/pause"), nil), http.StatusOK)
	for range 6 {
		e.now = e.now.Add(time.Hour)
		e.drain()
	}
	e.buildRollups()
	st := e.stats(m, "24h")
	if st.Checks != 1 || !near(st.Uptime, 100) {
		t.Errorf("checks %d uptime %v, want 1 at 100%%", st.Checks, fmtPtr(st.Uptime))
	}
}

// A result recorded after its bucket was built is added by a later build:
// builds look back as far as the longest timeout.
func TestRollupsTakeLateResults(t *testing.T) {
	e := newEnv(t) // 12:00
	e.signIn()
	m := e.monitorWith("slow", map[string]any{"interval_seconds": 900, "timeout_seconds": 600})
	e.now = e.now.Add(2 * time.Minute)
	e.seed(m.ID, e.now.Add(-time.Minute), "up", 10)
	e.buildRollups() // the newest bucket is now 12:00

	// A check claimed at 11:59 that took almost its whole timeout is
	// recorded at 12:09, after the builds at 12:02 and 12:07.
	e.now = e.now.Add(10 * time.Minute)
	e.seed(m.ID, time.Date(2026, 12, 1, 11, 59, 0, 0, time.UTC), "down", 590_000)
	e.buildRollups()
	st := e.stats(m, "24h")
	if st.Checks != 2 || st.Up != 1 {
		t.Errorf("checks %d up %d, want 2 and 1", st.Checks, st.Up)
	}
}

// Raw results go after their retention and the rollups stay; rollups go
// after theirs.
func TestRetention(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.monitorWith("retention", nil)
	old := e.now.Add(-20 * 24 * time.Hour)
	e.seed(m.ID, old, "down", 10)
	e.seed(m.ID, e.now.Add(-13*24*time.Hour), "up", 10)
	e.seed(m.ID, e.now.Add(-time.Hour), "up", 10)
	e.seed(m.ID, e.now.Add(-100*24*time.Hour), "up", 10)

	// Nothing is rolled up yet, so nothing is pruned.
	if err := e.s.PruneResults(t.Context(), 14); err != nil {
		t.Fatal(err)
	}
	if n := e.count("check_results"); n != 4 {
		t.Fatalf("%d results before the first build, want 4", n)
	}

	e.buildRollups()
	before := e.stats(m, "30d")
	if err := e.s.PruneResults(t.Context(), 14); err != nil {
		t.Fatal(err)
	}
	var oldest time.Time
	if err := e.pool.QueryRow(t.Context(), "SELECT min(checked_at) FROM check_results").Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if n := e.count("check_results"); n != 2 || oldest.Before(e.now.Add(-14*24*time.Hour)) {
		t.Errorf("%d results left, oldest %v; want the 2 of the last 14 days", n, oldest)
	}
	after := e.stats(m, "30d")
	if after.Checks != before.Checks || after.Up != before.Up || before.Checks != 3 {
		t.Errorf("30d stats %d/%d after pruning, %d/%d before", after.Up, after.Checks, before.Up, before.Checks)
	}
	// A later build doesn't lose the pruned results' buckets.
	e.now = e.now.Add(RollupEvery)
	e.buildRollups()
	if st := e.stats(m, "30d"); st.Checks != 3 {
		t.Errorf("30d checks %d after another build, want 3", st.Checks)
	}

	if err := e.s.PruneRollups(t.Context(), 90); err != nil {
		t.Fatal(err)
	}
	var stale int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM check_rollups WHERE bucket_start < $1", e.now.Add(-91*24*time.Hour)).Scan(&stale); err != nil {
		t.Fatal(err)
	}
	if stale != 0 || e.count("check_rollups") != 6 { // 3 hours and 3 days left
		t.Errorf("%d rollups older than 90 days, %d in all", stale, e.count("check_rollups"))
	}
}

func TestStatsRequests(t *testing.T) {
	e := newEnv(t)
	got := e.do(http.MethodGet, "/api/monitors/summary", nil)
	want(t, got, http.StatusUnauthorized)
	e.signIn()
	m := e.monitorWith("requests", nil)

	if st := e.stats(m, ""); st.Range != "24h" || st.Uptime != nil || st.Series == nil {
		t.Errorf("default range: %+v", st)
	}
	got = e.do(http.MethodGet, path(m, "/stats?range=1y"), nil)
	want(t, got, http.StatusBadRequest)
	if fields, _ := got.body["fields"].(map[string]any); fields["range"] == nil {
		t.Errorf("unknown range: %v", got.body)
	}
	want(t, e.do(http.MethodGet, "/api/monitors/999/stats", nil), http.StatusNotFound)
	want(t, e.do(http.MethodGet, "/api/monitors/x/stats", nil), http.StatusNotFound)
}
