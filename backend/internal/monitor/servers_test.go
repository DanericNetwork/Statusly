package monitor

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
)

func (e *env) servers() []Server {
	e.t.Helper()
	got := e.do(http.MethodGet, "/api/servers", nil)
	want(e.t, got, http.StatusOK)
	return decodeAs[struct{ Servers []Server }](e.t, got).Servers
}

func (e *env) serverHistory(location, rng string) ServerHistory {
	e.t.Helper()
	got := e.do(http.MethodGet, fmt.Sprintf("/api/servers/%s/metrics?range=%s", location, rng), nil)
	want(e.t, got, http.StatusOK)
	return decodeAs[ServerHistory](e.t, got)
}

func breachesEqual(got, want []servercheck.Breach) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.Metric != w.Metric || g.Mount != w.Mount || math.Abs(g.Value-w.Value) > 1e-9 || g.Threshold != w.Threshold {
			return false
		}
	}
	return true
}

// Every agent is a server: one with a server monitor shows its newest
// sample, its thresholds (off ones null) and which of them the sample is
// past; one without shows none of that.
func TestServers(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	web := e.addAgent("web")
	nas := e.addAgent("nas")
	m := e.create(map[string]any{
		"name": "NAS health", "type": servercheck.Type, "locations": []string{nas},
		"config": map[string]any{"cpu_percent": 50, "memory_percent": 0, "load": 1, "disks": []map[string]any{
			{"mount": "/data", "percent": 20}, {"mount": "/boot", "percent": 0},
		}},
	})
	// A server monitor on the master (its agent was revoked) belongs to no
	// server.
	if _, err := e.pool.Exec(t.Context(), `UPDATE monitor_locations SET location = 'master' WHERE monitor_id = $1`,
		e.serverMonitor("orphan", e.addAgent("gone")).ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM agents WHERE name = 'gone'`); err != nil {
		t.Fatal(err)
	}

	newest := e.now.Add(-time.Minute)
	e.record(nas,
		sample(t, m.ID, e.now.Add(-2*time.Minute), servercheck.Metrics{CPUPercent: 99}),
		sample(t, m.ID, newest, servercheck.Metrics{
			CPUPercent: 60, Load1: 0.5, MemoryUsedBytes: 99, MemoryTotalBytes: 100, UptimeSeconds: 7200,
			Disks: []servercheck.Disk{
				{Mount: "/", FSType: "ext4", UsedBytes: 25, AvailableBytes: 75, TotalBytes: 100},
				{Mount: "/boot", FSType: "vfat", UsedBytes: 99, AvailableBytes: 1, TotalBytes: 100},
				{Mount: "/data", FSType: "xfs", UsedBytes: 30, AvailableBytes: 70, TotalBytes: 100},
			},
		}),
	)

	list := e.servers()
	if len(list) != 2 || list[0].Name != "nas" || list[1].Name != "web" {
		t.Fatalf("servers %+v, want nas and web by name", list)
	}
	got := list[0]
	if got.Monitor == nil || got.Monitor.ID != m.ID || got.Monitor.Name != "NAS health" || got.Monitor.IntervalSeconds != m.IntervalSeconds {
		t.Errorf("monitor %+v", got.Monitor)
	}
	th := got.Thresholds
	if th == nil || !near(th.CPUPercent, 50) || th.MemoryPercent != nil || !near(th.DiskPercent, 90) || !near(th.Load, 1) ||
		len(th.Disks) != 2 || th.Disks[0].Mount != "/data" || !near(th.Disks[0].Percent, 20) || th.Disks[1].Percent != nil {
		t.Errorf("thresholds %+v", th)
	}
	if got.Latest == nil || !got.Latest.CheckedAt.Equal(newest) || got.Latest.CPUPercent != 60 || len(got.Latest.Disks) != 3 {
		t.Fatalf("latest %+v", got.Latest)
	}
	// Memory is off, /boot is ignored and / is below the default 90%.
	wantBreaches := []servercheck.Breach{
		{Metric: servercheck.MetricCPU, Value: 60, Threshold: 50},
		{Metric: servercheck.MetricDisk, Mount: "/data", Value: 30, Threshold: 20},
	}
	if !breachesEqual(got.Breaches, wantBreaches) {
		t.Errorf("breaches %+v, want %+v", got.Breaches, wantBreaches)
	}

	bare := list[1]
	if fmt.Sprint(bare.ID) != web || bare.Monitor != nil || bare.Thresholds != nil || bare.Latest != nil || bare.Breaches == nil || len(bare.Breaches) != 0 {
		t.Errorf("server without a monitor %+v", bare)
	}

	one := e.do(http.MethodGet, "/api/servers/"+nas, nil)
	want(t, one, http.StatusOK)
	if s := decodeAs[struct{ Server Server }](t, one).Server; s.Name != "nas" || !breachesEqual(s.Breaches, wantBreaches) {
		t.Errorf("one server %+v", s)
	}
	for _, id := range []string{"999", "abc", "0"} {
		got := e.do(http.MethodGet, "/api/servers/"+id, nil)
		want(t, got, http.StatusNotFound)
		if got.body["error"] != "This server doesn't exist." {
			t.Errorf("server %s: %v", id, got.body)
		}
	}
}

// The history has every sample of the last hour or day, per mount and per
// interface too, and hourly rollups for 7 and 30 days.
func TestServerHistory(t *testing.T) {
	e := newEnv(t) // now is 2026-12-01 12:00 UTC
	e.signIn()
	loc := e.addAgent("nas")
	m := e.serverMonitor("nas", loc)
	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC) }
	disk := func(mount string, used, available int64) servercheck.Disk {
		return servercheck.Disk{Mount: mount, FSType: "ext4", UsedBytes: used, AvailableBytes: available, TotalBytes: used + available}
	}
	nic := func(name string, rx, tx float64) servercheck.Interface {
		return servercheck.Interface{Name: name, RxBytesPerSecond: rx, TxBytesPerSecond: tx}
	}
	e.record(loc,
		sample(t, m.ID, at(10, 10), servercheck.Metrics{
			CPUPercent: 10, Load1: 1, Load5: 2, Load15: 3,
			Disks:      []servercheck.Disk{disk("/", 20, 80), disk("/data", 50, 50)},
			Interfaces: []servercheck.Interface{nic("eth0", 100, 10)},
		}),
		sample(t, m.ID, at(10, 40), servercheck.Metrics{
			CPUPercent: 30, Load1: 3, Load5: 4, Load15: 5,
			Disks:      []servercheck.Disk{disk("/", 40, 60)},
			Interfaces: []servercheck.Interface{nic("eth0", 300, 30), nic("wg0", 8, 4)},
		}),
		sample(t, m.ID, at(11, 30), servercheck.Metrics{
			CPUPercent: 20, Load1: 0.5, Load5: 0.25, Load15: 0.125,
			Disks:      []servercheck.Disk{disk("/", 10, 90)},
			Interfaces: []servercheck.Interface{nic("eth0", 1, 2)},
		}),
	)

	hour := e.serverHistory(loc, "1h")
	if hour.Range != "1h" || hour.Resolution != "raw" || !hour.From.Equal(e.now.Add(-time.Hour)) || len(hour.Series) != 1 {
		t.Fatalf("1h: %+v", hour)
	}
	if p := hour.Series[0]; !p.At.Equal(at(11, 30)) || !near(p.Load5, 0.25) || !near(p.Load15, 0.125) {
		t.Errorf("1h point %+v", p)
	}
	if len(hour.Disks) != 1 || hour.Disks[0].Mount != "/" || len(hour.Disks[0].Points) != 1 || hour.Disks[0].Points[0].UsedPercent != 10 ||
		len(hour.Interfaces) != 1 || hour.Interfaces[0].Points[0].TxBytesPerSecond != 2 {
		t.Errorf("1h details: disks %+v, interfaces %+v", hour.Disks, hour.Interfaces)
	}

	day24 := e.serverHistory(loc, "")
	if day24.Range != "24h" || day24.Resolution != "raw" || len(day24.Series) != 3 {
		t.Fatalf("24h: %+v", day24)
	}
	if d := day24.Disks; len(d) != 2 || d[0].Mount != "/" || len(d[0].Points) != 3 || d[1].Mount != "/data" ||
		len(d[1].Points) != 1 || d[1].Points[0].UsedPercent != 50 || d[1].Points[0].UsedPercentMax != 50 {
		t.Errorf("24h disks %+v", d)
	}
	if n := day24.Interfaces; len(n) != 2 || n[0].Name != "eth0" || len(n[0].Points) != 3 || n[1].Name != "wg0" || n[1].Points[0].RxBytesPerSecond != 8 {
		t.Errorf("24h interfaces %+v", n)
	}

	// The rollups come with the next build.
	if week := e.serverHistory(loc, "7d"); len(week.Series) != 0 || len(week.Disks) != 0 || len(week.Interfaces) != 0 {
		t.Errorf("7d before the build: %+v", week)
	}
	e.buildRollups()
	for _, rng := range []string{"7d", "30d"} {
		h := e.serverHistory(loc, rng)
		if h.Resolution != PeriodHour || !h.From.Equal(bucketStart(e.now.Add(-serverRanges[rng].length), PeriodHour)) || len(h.Series) != 2 {
			t.Fatalf("%s: %+v", rng, h)
		}
		if p := h.Series[0]; !p.At.Equal(at(10, 0)) || p.Samples != 2 || p.CPUPercentMax != 30 || !near(p.Load5, 3) || !near(p.Load15, 4) {
			t.Errorf("%s first bucket %+v", rng, p)
		}
		d := h.Disks
		if len(d) != 2 || d[0].Mount != "/" || len(d[0].Points) != 2 || d[1].Mount != "/data" || len(d[1].Points) != 1 {
			t.Fatalf("%s disks %+v", rng, d)
		}
		if p := d[0].Points[0]; !p.At.Equal(at(10, 0)) || math.Abs(p.UsedPercent-30) > 1e-9 || p.UsedPercentMax != 40 {
			t.Errorf("%s / at 10:00 %+v, want 30%% on average, 40%% at most", rng, p)
		}
		n := h.Interfaces
		if len(n) != 2 || n[0].Name != "eth0" || len(n[0].Points) != 2 || n[0].Points[0].RxBytesPerSecond != 200 || n[0].Points[0].TxBytesPerSecond != 20 ||
			n[1].Name != "wg0" || len(n[1].Points) != 1 || n[1].Points[0].RxBytesPerSecond != 8 {
			t.Errorf("%s interfaces %+v", rng, n)
		}
	}

	// Building again changes nothing; pruning goes by bucket start.
	e.buildRollups()
	if n := e.count("server_disk_rollups"); n != 3 {
		t.Errorf("%d disk rollups after a second build, want 3", n)
	}
	e.now = e.now.Add(400 * day)
	if err := e.s.PruneRollups(t.Context(), 365); err != nil {
		t.Fatal(err)
	}
	if d, i := e.count("server_disk_rollups"), e.count("server_interface_rollups"); d != 0 || i != 0 {
		t.Errorf("%d disk and %d interface rollups after pruning, want none", d, i)
	}
}

// A bad range is a 400; a server without a server monitor has no history.
func TestServerHistoryRequests(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	loc := e.addAgent("bare")

	got := e.do(http.MethodGet, "/api/servers/"+loc+"/metrics?range=90d", nil)
	want(t, got, http.StatusBadRequest)
	if fields, _ := got.body["fields"].(map[string]any); fields["range"] != "Use 1h, 24h, 7d or 30d." {
		t.Errorf("unknown range: %v", got.body)
	}
	got = e.do(http.MethodGet, "/api/servers/"+loc+"/metrics", nil)
	want(t, got, http.StatusNotFound)
	if got.body["code"] != "no_monitor" {
		t.Errorf("without a monitor: %v", got.body)
	}
	want(t, e.do(http.MethodGet, "/api/servers/999/metrics", nil), http.StatusNotFound)

	e.serverMonitor("bare", loc)
	if h := e.serverHistory(loc, "30d"); h.Series == nil || h.Disks == nil || h.Interfaces == nil {
		t.Errorf("empty history %+v, want empty lists", h)
	}
}
