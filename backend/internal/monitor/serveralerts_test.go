package monitor

import (
	"fmt"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
)

// serverAlertMonitor is a server monitor on a new online agent with config,
// linked to a webhook channel; it returns the monitor, its location and the
// webhook.
func (e *env) serverAlertMonitor(config map[string]any) (Monitor, string, *hook) {
	e.t.Helper()
	h := newHook(e.t)
	ch := e.channel("Hook", h.srv.URL, false, true)
	_, loc := e.onlineAgent("web-1")
	m := e.create(map[string]any{
		"name": "web-1", "type": servercheck.Type, "locations": []string{loc}, "config": config, "channel_ids": []int64{ch},
	})
	return m, loc, h
}

// events lists the event kinds of the webhooks h got.
func events(h *hook) []string {
	var out []string
	for _, b := range h.received() {
		out = append(out, fmt.Sprint(b["event"]))
	}
	return out
}

// A breach whose action is notify sends a server alert once it has lasted
// its time and another when it ends, and the monitor stays up throughout.
func TestServerAlertNotifies(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m, loc, h := e.serverAlertMonitor(map[string]any{
		"cpu_percent": 80, "alerts": map[string]any{"cpu": map[string]any{"action": "notify", "for_minutes": 5}},
	})
	booted := e.now.Add(-time.Hour)
	cpu := func(v float64) servercheck.Metrics {
		return servercheck.Metrics{CPUPercent: v, UptimeSeconds: int64(e.now.Sub(booted) / time.Second)}
	}

	steps := []struct {
		after time.Duration // since the previous step
		cpu   float64
		sent  []string
	}{
		{0, 95, nil},
		{4 * time.Minute, 95, nil},
		{time.Minute, 96, []string{"server_alert"}},
		{time.Minute, 97, []string{"server_alert"}},
		{2 * time.Minute, 10, []string{"server_alert", "server_alert_resolved"}},
		{time.Minute, 10, []string{"server_alert", "server_alert_resolved"}},
	}
	for i, st := range steps {
		e.now = e.now.Add(st.after)
		e.record(loc, sample(t, m.ID, e.now, cpu(st.cpu)))
		e.sendAlerts()
		if got := events(h); fmt.Sprint(got) != fmt.Sprint(st.sent) {
			t.Fatalf("step %d: webhooks %v, want %v", i+1, got, st.sent)
		}
		if s := e.status(m.ID); s != StatusUp {
			t.Fatalf("step %d: status %s, want up", i+1, s)
		}
	}
	if n := e.count("server_breaches"); n != 0 {
		t.Errorf("%d breaches kept after the end, want 0", n)
	}

	bodies := h.received()
	checks := []struct {
		field     string
		got, want any
	}{
		{"alert message", bodies[0]["message"], "web-1: CPU is at 96% (threshold 80%). It has been over the threshold for 5 minutes."},
		{"alert breach", fmt.Sprint(bodies[0]["breach"]), fmt.Sprint(map[string]any{"metric": "cpu", "value": 96.0, "threshold": 80.0})},
		{"alert link", bodies[0]["url"], fmt.Sprintf("https://status.example.com/monitors/%d", m.ID)},
		{"resolved message", bodies[1]["message"], "web-1: CPU is back under its threshold of 80%. It was over for 8 minutes."},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.field, c.got, c.want)
		}
	}
}

// A breach whose action is down takes the monitor down only once it has
// lasted its time, by when the master saw it start: the agent's own count
// doesn't matter.
func TestServerAlertMarksDownAfterItsTime(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m, loc, h := e.serverAlertMonitor(map[string]any{
		"alerts": map[string]any{"disk": map[string]any{"action": "down", "for_minutes": 2}},
	})
	disk := func(used int64) servercheck.Metrics {
		return servercheck.Metrics{Disks: []servercheck.Disk{{Mount: "/data", UsedBytes: used, AvailableBytes: 100 - used, TotalBytes: 100}}}
	}

	steps := []struct {
		after  time.Duration
		used   int64
		status string
		sent   []string
	}{
		{0, 95, StatusUp, nil},
		{time.Minute, 95, StatusUp, nil},
		{time.Minute, 96, StatusDown, []string{"monitor_down"}},
		{time.Minute, 50, StatusUp, []string{"monitor_down", "monitor_up"}},
	}
	for i, st := range steps {
		e.now = e.now.Add(st.after)
		e.record(loc, sample(t, m.ID, e.now, disk(st.used)))
		e.sendAlerts()
		if s := e.status(m.ID); s != st.status {
			t.Fatalf("step %d: status %s, want %s", i+1, s, st.status)
		}
		if got := events(h); fmt.Sprint(got) != fmt.Sprint(st.sent) {
			t.Fatalf("step %d: webhooks %v, want %v", i+1, got, st.sent)
		}
	}
	if got := h.received()[0]["reason"]; got != "Disk /data is 96% full (threshold 90%)." {
		t.Errorf("down reason %v", got)
	}
}

// A restart of the server (its uptime started over) sends server_rebooted
// when notify_reboot is on; the first sample and a growing uptime don't.
func TestServerAlertOnRestart(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint("notify_reboot=", on), func(t *testing.T) {
			e := newEnv(t)
			e.signIn()
			m, loc, h := e.serverAlertMonitor(map[string]any{"notify_reboot": on})
			up := func(seconds int64) servercheck.Metrics { return servercheck.Metrics{UptimeSeconds: seconds} }

			e.record(loc, sample(t, m.ID, e.now, up(86400)))
			e.now = e.now.Add(time.Minute)
			e.record(loc, sample(t, m.ID, e.now, up(86460)))
			e.now = e.now.Add(time.Minute)
			e.record(loc, sample(t, m.ID, e.now, up(45)))
			e.sendAlerts()

			want := []string(nil)
			if on {
				want = []string{"server_rebooted"}
			}
			if got := events(h); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("webhooks %v, want %v", got, want)
			}
			if on {
				if got := h.received()[0]["message"]; got != "web-1: the server restarted. It has been up for 45 seconds." {
					t.Errorf("message %v", got)
				}
			}
		})
	}
}

// During maintenance a breach that lasts sends no alert; it goes out at the
// first sample after, when the breach is still on.
func TestServerAlertWaitsForMaintenance(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m, loc, h := e.serverAlertMonitor(map[string]any{
		"memory_percent": 50, "alerts": map[string]any{"memory": map[string]any{"action": "notify", "for_minutes": 0}},
	})
	full := servercheck.Metrics{MemoryUsedBytes: 90, MemoryTotalBytes: 100}

	e.record(loc, sample(t, m.ID, e.now, servercheck.Metrics{MemoryUsedBytes: 10, MemoryTotalBytes: 100}))
	e.enterMaintenance(m.ID, "upgrade")
	e.now = e.now.Add(time.Minute)
	e.record(loc, sample(t, m.ID, e.now, full))
	e.sendAlerts()
	if got := events(h); len(got) != 0 {
		t.Fatalf("webhooks during maintenance %v, want none", got)
	}
	e.leaveMaintenance(m.ID)
	e.now = e.now.Add(time.Minute)
	e.record(loc, sample(t, m.ID, e.now, full))
	e.sendAlerts()
	if got := events(h); fmt.Sprint(got) != "[server_alert]" {
		t.Errorf("webhooks after maintenance %v, want [server_alert]", got)
	}
}
