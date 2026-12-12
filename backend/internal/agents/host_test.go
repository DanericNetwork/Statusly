package agents

import (
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// hostPort returns the port of a TCP listener on 127.0.0.1 that stays
// open (open true) or of one already closed, so connecting is refused.
func hostPort(t *testing.T, open bool) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if open {
		t.Cleanup(func() { _ = l.Close() })
	} else {
		_ = l.Close()
	}
	return port
}

// publiclyReachable turns the agent's host check on: a TCP check of port
// on 127.0.0.1 from the master.
func (b *browser) publiclyReachable(id int64, port int) Agent {
	b.e.t.Helper()
	got := b.do(http.MethodPatch, "/api/admin/agents/"+strconv.FormatInt(id, 10), map[string]any{
		"host_check": map[string]any{"method": "tcp", "address": "127.0.0.1", "port": port},
	})
	want(b.e.t, got, http.StatusOK)
	return decode[Agent](b.e.t, got.body["agent"])
}

// goOffline lets the agent miss three polls and marks it offline.
func (e *env) goOffline() {
	e.t.Helper()
	e.now = e.now.Add(OfflineAfter + time.Second)
	if err := e.s.MarkOffline(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) alerts(kind string) int {
	e.t.Helper()
	return e.count("SELECT count(*) FROM notifications WHERE event = $1", kind)
}

func (e *env) agentEvents(id int64) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), "SELECT kind FROM agent_events WHERE agent_id = $1 ORDER BY at, id", id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			e.t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	return kinds
}

// An agent that stops while its host still answers gets one alert: the
// agent is offline, the host is reachable. Coming back says how long it
// was offline and what the check saw.
func TestOfflineAgentHostReachable(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	ch := e.channel()
	admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), ch)
	got := admin.publiclyReachable(a.ID, hostPort(t, true))
	if got.HostCheck == nil || got.HostCheck.Method != "tcp" || got.HostCheck.Address != "127.0.0.1" ||
		len(got.HostCheck.Locations) != 1 || got.HostCheck.Locations[0] != "master" {
		t.Fatalf("host check %+v", got.HostCheck)
	}

	e.goOffline()
	if n := e.alerts("agent_offline"); n != 0 {
		t.Fatalf("%d plain offline alerts while the host is checked, want 0", n)
	}
	if err := e.s.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE event = 'agent_offline_host_reachable' AND channel_id = $1", ch); n != 1 {
		t.Errorf("%d host reachable alerts, want 1", n)
	}
	if n := e.alerts("agent_offline") + e.alerts("agent_offline_host_unreachable"); n != 0 {
		t.Errorf("%d other offline alerts, want 0", n)
	}
	// The answer is given once.
	if err := e.s.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.alerts("agent_offline_host_reachable"); n != 1 {
		t.Errorf("%d host reachable alerts after another run, want 1", n)
	}
	if n := e.alerts("monitor_down") + e.alerts("monitor_up"); n != 0 {
		t.Errorf("%d monitor alerts, want none: the host monitor's are folded in", n)
	}

	e.now = e.now.Add(10 * time.Minute)
	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil), http.StatusOK)
	var host string
	var offline int64
	err := e.pool.QueryRow(t.Context(), `SELECT payload ->> 'host', (payload ->> 'offline_seconds')::bigint
		FROM notifications WHERE event = 'agent_online'`).Scan(&host, &offline)
	if err != nil {
		t.Fatal(err)
	}
	if host != "reachable" || offline != int64((10*time.Minute)/time.Second) {
		t.Errorf("online alert host %q offline %ds", host, offline)
	}
	kinds := e.agentEvents(a.ID)
	wantKinds := []string{"online", "offline", "host_reachable", "online"}
	if len(kinds) != len(wantKinds) {
		t.Fatalf("events %v, want %v", kinds, wantKinds)
	}
	for i := range kinds {
		if kinds[i] != wantKinds[i] {
			t.Fatalf("events %v, want %v", kinds, wantKinds)
		}
	}
	var probe string
	if err := e.pool.QueryRow(t.Context(), "SELECT host_probe FROM agents WHERE id = $1", a.ID).Scan(&probe); err != nil {
		t.Fatal(err)
	}
	if probe != "" {
		t.Errorf("host_probe %q after coming back, want empty", probe)
	}
}

// An agent whose host doesn't answer either gets "host unreachable", with
// the check's message.
func TestOfflineAgentHostUnreachable(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, _ := e.enrolled(admin, "Office")
	admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), e.channel())
	admin.publiclyReachable(a.ID, hostPort(t, false))

	e.goOffline()
	if err := e.s.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	var reason string
	err := e.pool.QueryRow(t.Context(), `SELECT payload ->> 'reason' FROM notifications
		WHERE event = 'agent_offline_host_unreachable'`).Scan(&reason)
	if err != nil {
		t.Fatalf("no host unreachable alert: %v", err)
	}
	if reason == "" {
		t.Error("host unreachable alert without the check's message")
	}
	if n := e.alerts("agent_offline") + e.alerts("agent_offline_host_reachable"); n != 0 {
		t.Errorf("%d other offline alerts, want 0", n)
	}
	// Every try is a check of the master location.
	if n := e.count("SELECT count(*) FROM check_results r JOIN monitors m ON m.id = r.monitor_id WHERE m.host_of_agent = $1 AND r.source = 'master'", a.ID); n != 3 {
		t.Errorf("%d probe results, want 3 (retries + 1)", n)
	}
	if n := e.alerts("monitor_down"); n != 0 {
		t.Errorf("%d monitor down alerts, want none", n)
	}
}

// Without the setting, the offline alert is the plain one, sent at once.
func TestOfflineAgentWithoutHostCheck(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, _ := e.enrolled(admin, "Office")
	admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), e.channel())

	e.goOffline()
	if n := e.alerts("agent_offline"); n != 1 {
		t.Errorf("%d offline alerts, want 1", n)
	}
	if n := e.count("SELECT count(*) FROM agents WHERE host_probe <> ''"); n != 0 {
		t.Errorf("%d agents with a host probe, want 0", n)
	}
}

// An agent that comes back before its host was checked still gets its
// offline alert, plain, before the one that it is back.
func TestAgentBackBeforeHostAnswer(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), e.channel())
	admin.publiclyReachable(a.ID, hostPort(t, true))

	e.goOffline()
	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil), http.StatusOK)
	if err := e.s.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.alerts("agent_offline"); n != 1 {
		t.Errorf("%d plain offline alerts, want 1", n)
	}
	if n := e.alerts("agent_online"); n != 1 {
		t.Errorf("%d online alerts, want 1", n)
	}
	if n := e.alerts("agent_offline_host_reachable"); n != 0 {
		t.Errorf("%d host reachable alerts after the agent came back, want 0", n)
	}
}

// The agent's settings own its host monitor: the monitor routes refuse to
// change it, renaming the agent renames it, and turning the setting off
// deletes it.
func TestHostMonitorBelongsToAgent(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, _ := e.enrolled(admin, "Office")
	id := strconv.FormatInt(a.ID, 10)
	got := admin.publiclyReachable(a.ID, 22)
	mid := strconv.FormatInt(got.HostCheck.MonitorID, 10)

	for _, req := range []struct{ method, path string }{
		{http.MethodPatch, "/api/monitors/" + mid},
		{http.MethodDelete, "/api/monitors/" + mid},
		{http.MethodPost, "/api/monitors/" + mid + "/pause"},
	} {
		res := admin.do(req.method, req.path, map[string]any{"name": "Mine"})
		want(t, res, http.StatusConflict)
		if res.body["code"] != "host_monitor" {
			t.Errorf("%s %s: code %v", req.method, req.path, res.body["code"])
		}
	}

	want(t, admin.do(http.MethodPatch, "/api/admin/agents/"+id, map[string]any{"name": "Basement"}), http.StatusOK)
	var name string
	if err := e.pool.QueryRow(t.Context(), "SELECT name FROM monitors WHERE id = $1", got.HostCheck.MonitorID).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "Host of Basement" {
		t.Errorf("host monitor named %q after renaming the agent", name)
	}

	res := admin.do(http.MethodPatch, "/api/admin/agents/"+id, map[string]any{
		"host_check": map[string]any{"method": "ping", "address": "127.0.0.1", "locations": []string{id}},
	})
	want(t, res, http.StatusUnprocessableEntity)
	if fields, _ := res.body["fields"].(map[string]any); fields["host_check.locations"] == nil {
		t.Errorf("fields %v, want host_check.locations", res.body["fields"])
	}
	res = admin.do(http.MethodPatch, "/api/admin/agents/"+id, map[string]any{
		"host_check": map[string]any{"method": "tcp", "address": "127.0.0.1", "port": 0},
	})
	want(t, res, http.StatusUnprocessableEntity)
	if fields, _ := res.body["fields"].(map[string]any); fields["host_check.port"] == nil {
		t.Errorf("fields %v, want host_check.port", res.body["fields"])
	}

	res = admin.do(http.MethodPatch, "/api/admin/agents/"+id, map[string]any{"host_check": nil})
	want(t, res, http.StatusOK)
	if decode[Agent](t, res.body["agent"]).HostCheck != nil {
		t.Error("host check still on after turning it off")
	}
	if n := e.count("SELECT count(*) FROM monitors WHERE id = $1", got.HostCheck.MonitorID); n != 0 {
		t.Error("host monitor kept after turning the check off")
	}
}

// Revoking an agent deletes its host monitor.
func TestRevokeDeletesHostMonitor(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, _ := e.enrolled(admin, "Office")
	admin.publiclyReachable(a.ID, 22)
	want(t, admin.do(http.MethodDelete, "/api/admin/agents/"+strconv.FormatInt(a.ID, 10), nil), http.StatusNoContent)
	if n := e.count("SELECT count(*) FROM monitors"); n != 0 {
		t.Errorf("%d monitors after revoking, want 0", n)
	}
}

func TestHostAnswer(t *testing.T) {
	up, down := "up", "down"
	refused := "connection refused"
	tests := []struct {
		name          string
		seen          []seenFrom
		probed, after bool
		want          string
	}{
		{"master reaches it", []seenFrom{{location: "master", status: &up}}, true, false, probeReachable},
		{"master fails", []seenFrom{{location: "master", status: &down, message: &refused}}, true, false, probeUnreachable},
		{"another agent reaches it", []seenFrom{{location: "master", status: &down}, {location: "2", status: &up}}, true, false, probeReachable},
		{"offline agents don't count", []seenFrom{{location: "master", status: &down}, {location: "2", offline: true, status: &up}}, true, false, probeUnreachable},
		{"agents only, not checked yet", []seenFrom{{location: "2"}}, false, false, probePending},
		{"agents only, all down", []seenFrom{{location: "2", status: &down}}, false, false, probeUnreachable},
		{"agents only, some checked, time up", []seenFrom{{location: "2", status: &down}, {location: "3"}}, false, true, probeUnreachable},
		{"nothing at all, time up", nil, false, true, probeUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := hostAnswer(tt.seen, tt.probed, tt.after); got != tt.want {
				t.Errorf("hostAnswer = %q, want %q", got, tt.want)
			}
		})
	}
}
