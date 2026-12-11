package agents

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
)

// addServerMonitor creates a server monitor that runs on the agent at
// location.
func (b *browser) addServerMonitor(name, location string) monitor.Monitor {
	b.e.t.Helper()
	got := b.do(http.MethodPost, "/api/monitors", map[string]any{"name": name, "type": servercheck.Type, "locations": []string{location}})
	want(b.e.t, got, http.StatusCreated)
	return decode[monitor.Monitor](b.e.t, got.body["monitor"])
}

// An agent's server results carry their metrics to the master, which
// stores them for server monitors only. Metrics that don't pass are
// skipped, and their result still counts.
func TestServerMetricsIngest(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "nas")
	loc := strconv.FormatInt(a.ID, 10)
	server := admin.addServerMonitor("nas", loc)
	web := admin.addMonitor("Intranet", loc)

	metrics, err := json.Marshal(servercheck.Metrics{
		CPUPercent: 12.5, Load1: 0.4, MemoryUsedBytes: 1 << 30, MemoryTotalBytes: 4 << 30,
		Disks: []servercheck.Disk{
			{Mount: "/", FSType: "ext4", UsedBytes: 40, AvailableBytes: 60, TotalBytes: 110},
			{Mount: "/data", FSType: "xfs", UsedBytes: 90, AvailableBytes: 10, TotalBytes: 100},
		},
		Interfaces: []servercheck.Interface{{Name: "eth0", RxBytesPerSecond: 10.5, TxBytesPerSecond: 3}, {Name: "eth1", RxBytesPerSecond: 1, TxBytesPerSecond: 1}},
		OS:         "Debian GNU/Linux 12 (bookworm)", Kernel: "6.1.0-18-amd64",
	})
	if err != nil {
		t.Fatal(err)
	}
	first, second := e.now.Add(-2*time.Minute), e.now.Add(-time.Minute)
	want(t, e.sendBatch(credential, 1,
		sentResult{MonitorID: server.ID, CheckedAt: first, Status: "up", Metrics: metrics},
		sentResult{MonitorID: server.ID, CheckedAt: second, Status: "up", Metrics: json.RawMessage(`{"cpu_percent": 150}`)},
		sentResult{MonitorID: web.ID, CheckedAt: first, Status: "up", Metrics: metrics},
	), http.StatusOK)

	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", server.ID); n != 2 {
		t.Errorf("%d results of the server monitor, want 2", n)
	}
	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", web.ID); n != 1 {
		t.Errorf("%d results of the http monitor, want 1", n)
	}
	if n := e.count("SELECT count(*) FROM server_metrics WHERE monitor_id = $1", web.ID); n != 0 {
		t.Errorf("%d samples of the http monitor, want none", n)
	}
	if s := e.monitorStatus(server.ID); s != "up" {
		t.Errorf("server monitor %s, want up", s)
	}

	var at time.Time
	var cpu, rx, tx float64
	var disk *float64
	err = e.pool.QueryRow(t.Context(), `SELECT checked_at, cpu_percent, disk_used_percent, net_rx_bytes_per_second, net_tx_bytes_per_second
		FROM server_metrics WHERE monitor_id = $1`, server.ID).Scan(&at, &cpu, &disk, &rx, &tx)
	if err != nil {
		t.Fatalf("the one sample of the server monitor: %v", err)
	}
	if !at.Equal(first) || cpu != 12.5 || disk == nil || *disk != 90 || rx != 11.5 || tx != 4 {
		t.Errorf("sample at %v: cpu %v, disk %v, rx %v, tx %v", at, cpu, disk, rx, tx)
	}

	got := admin.do(http.MethodGet, "/api/monitors/"+strconv.FormatInt(server.ID, 10)+"/server-metrics", nil)
	want(t, got, http.StatusOK)
	latest := decode[monitor.ServerMetrics](t, got.body).Latest
	if latest == nil || latest.CPUPercent != 12.5 || latest.OS != "Debian GNU/Linux 12 (bookworm)" || len(latest.Disks) != 2 ||
		latest.Disks[1].UsedPercent != 90 || len(latest.Interfaces) != 2 {
		t.Errorf("latest %+v", latest)
	}
}
