package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
)

// enrolled adds an agent as admin, enrolls it and returns it with its
// credential.
func (e *env) enrolled(admin *browser, name string) (Agent, string) {
	e.t.Helper()
	a, enrollment := admin.create(name)
	return a, e.enroll(enrollment.Token)
}

// addMonitor creates an HTTP monitor that runs from location, linked to
// the given notification channels.
func (b *browser) addMonitor(name, location string, channels ...int64) monitor.Monitor {
	b.e.t.Helper()
	if channels == nil {
		channels = []int64{}
	}
	got := b.do(http.MethodPost, "/api/monitors", map[string]any{
		"name": name, "type": "http", "config": map[string]any{"url": "https://intranet.example/health"},
		"locations": []string{location}, "channel_ids": channels,
	})
	want(b.e.t, got, http.StatusCreated)
	return decode[monitor.Monitor](b.e.t, got.body["monitor"])
}

// channel adds a notification channel and returns its id.
func (e *env) channel() int64 {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `INSERT INTO notification_channels (name, type, config, created_at, updated_at)
		VALUES ('Hook', 'webhook', '{}', now(), now()) RETURNING id`).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

type sentResult struct {
	MonitorID       int64           `json:"monitor_id"`
	CheckedAt       time.Time       `json:"checked_at"`
	Status          string          `json:"status"`
	LatencyMs       *int32          `json:"latency_ms"`
	Message         string          `json:"message"`
	NotifiedLocally bool            `json:"notified_locally,omitempty"`
	Metrics         json.RawMessage `json:"metrics,omitempty"`
}

// sendBatch posts a batch of results with an agent's credential.
func (e *env) sendBatch(credential string, seq int64, results ...sentResult) answer {
	e.t.Helper()
	if results == nil {
		results = []sentResult{}
	}
	return e.agent(http.MethodPost, "/api/agent/v1/results", credential, "203.0.113.7", map[string]any{"seq": seq, "results": results})
}

func (e *env) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), query, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) monitorStatus(id int64) string {
	e.t.Helper()
	var status string
	if err := e.pool.QueryRow(e.t.Context(), "SELECT status FROM monitors WHERE id = $1", id).Scan(&status); err != nil {
		e.t.Fatal(err)
	}
	return status
}

func (e *env) agentStatus(id int64) string {
	e.t.Helper()
	var status string
	if err := e.pool.QueryRow(e.t.Context(), "SELECT status FROM agents WHERE id = $1", id).Scan(&status); err != nil {
		e.t.Fatal(err)
	}
	return status
}

// An HTTP monitor assigned to an agent is in that agent's config, not the
// master's queue, and the results the agent sends show tagged with it.
func TestAgentRunsItsMonitors(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	member := e.signUp("ada@example.com", auth.RoleMember)
	a, credential := e.enrolled(admin, "Office")
	loc := strconv.FormatInt(a.ID, 10)

	m := member.addMonitor("Intranet", loc)
	if !slices.Equal(m.Locations, []string{loc}) {
		t.Fatalf("locations %q, want %q", m.Locations, loc)
	}
	onMaster := member.addMonitor("Website", monitor.LocationMaster)
	if e.count("SELECT count(*) FROM monitor_locations WHERE location = 'master'") != 1 {
		t.Error("the agent's monitor is in the master's queue")
	}

	got := e.agent(http.MethodGet, "/api/agent/v1/config", credential, "203.0.113.7", nil)
	want(t, got, http.StatusOK)
	cfg := decode[agentapi.Config](t, got.body)
	if len(cfg.Monitors) != 1 || cfg.Monitors[0].ID != m.ID || cfg.Monitors[0].Type != "http" ||
		string(cfg.Monitors[0].Config) != `{"url":"https://intranet.example/health"}` {
		t.Fatalf("config %s", got.raw)
	}
	if etag := got.header.Get("ETag"); etag != `"`+cfg.Revision+`"` || cfg.Revision == "" {
		t.Errorf("ETag %q for revision %q", etag, cfg.Revision)
	}
	notModified := e.agentWith(credential, map[string]string{"If-None-Match": `"` + cfg.Revision + `"`}, "")
	want(t, notModified, http.StatusNotModified)

	got = e.sendBatch(credential, 1,
		sentResult{MonitorID: m.ID, CheckedAt: e.now.Add(-time.Second), Status: "up", LatencyMs: new(int32(42))},
		// Not this agent's monitor: skipped.
		sentResult{MonitorID: onMaster.ID, CheckedAt: e.now, Status: "down", Message: "forged"},
	)
	want(t, got, http.StatusOK)
	if got.body["acked_seq"] != float64(1) {
		t.Errorf("answer %s", got.raw)
	}

	results := member.do(http.MethodGet, "/api/monitors/"+strconv.FormatInt(m.ID, 10)+"/results", nil)
	want(t, results, http.StatusOK)
	list := decode[[]monitor.Result](t, results.body["results"])
	if len(list) != 1 || list[0].Source != loc || list[0].Status != "up" || *list[0].LatencyMs != 42 {
		t.Fatalf("results %s", results.raw)
	}
	if s := e.monitorStatus(m.ID); s != "up" {
		t.Errorf("monitor %s, want up", s)
	}
	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", onMaster.ID); n != 0 {
		t.Errorf("an agent wrote %d results for a monitor it doesn't run", n)
	}
}

// agentWith calls GET /api/agent/v1/config with extra headers and query.
func (e *env) agentWith(credential string, header map[string]string, query string) answer {
	e.t.Helper()
	h := map[string]string{"Authorization": "Bearer " + credential, "X-Forwarded-For": "203.0.113.7"}
	for k, v := range header {
		h[k] = v
	}
	return e.send(http.DefaultClient, http.MethodGet, "/api/agent/v1/config"+query, nil, h)
}

// A batch sent twice is stored once, and the answer is the highest batch
// stored either way.
func TestBatchIsStoredOnce(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	m := admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10))
	batch := []sentResult{
		{MonitorID: m.ID, CheckedAt: e.now.Add(-2 * time.Second), Status: "up"},
		{MonitorID: m.ID, CheckedAt: e.now.Add(-time.Second), Status: "up"},
	}

	for range 2 {
		got := e.sendBatch(credential, 1, batch...)
		want(t, got, http.StatusOK)
		if got.body["acked_seq"] != float64(1) {
			t.Fatalf("answer %s", got.raw)
		}
	}
	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", m.ID); n != 2 {
		t.Errorf("%d results stored, want 2", n)
	}

	// Concurrent copies of the next batch wait for each other.
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { e.sendBatch(credential, 2, sentResult{MonitorID: m.ID, CheckedAt: e.now, Status: "up"}) })
	}
	wg.Wait()
	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", m.ID); n != 3 {
		t.Errorf("%d results stored after three copies of batch 2, want 3", n)
	}

	got := e.sendBatch(credential, 0)
	want(t, got, http.StatusUnprocessableEntity)
	got = e.sendBatch(credential, 3, sentResult{MonitorID: m.ID, CheckedAt: e.now, Status: "sideways"})
	want(t, got, http.StatusUnprocessableEntity)
	if fields, _ := got.body["fields"].(map[string]any); fields["results.0.status"] == nil {
		t.Errorf("fields %s", got.raw)
	}
}

// Results an agent held back replay in checked_at order through the state
// machine: the monitor goes down only after its retries, at the time of
// the check that took it down. An alert the agent already sent is logged
// as sent by the agent, and not queued again, for its local alert
// channels; the monitor's other channels get it as usual. Late results ask
// the rollups for a backfill.
func TestHeldBackResultsReplay(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	loc := strconv.FormatInt(a.ID, 10)
	ch, other := e.channel(), e.channel()
	m := admin.addMonitor("Intranet", loc, ch, other)
	got := admin.do(http.MethodPatch, "/api/monitors/"+strconv.FormatInt(m.ID, 10), map[string]any{"retries": 1})
	want(t, got, http.StatusOK)
	got = admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": true, "local_alert_channel_ids": []int64{ch}})
	want(t, got, http.StatusOK)

	// The monitor's checks begin after it was made (with the real clock);
	// the agent sends them an hour later.
	start := time.Now().UTC().Add(time.Second).Truncate(time.Second)
	e.now = start.Add(time.Hour)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	// Sent out of order; the second failure takes it down, and the agent
	// alerted for that itself.
	got = e.sendBatch(credential, 1,
		sentResult{MonitorID: m.ID, CheckedAt: at(2), Status: "down", Message: "timeout", NotifiedLocally: true},
		sentResult{MonitorID: m.ID, CheckedAt: at(0), Status: "up"},
		sentResult{MonitorID: m.ID, CheckedAt: at(1), Status: "down", Message: "timeout"},
		sentResult{MonitorID: m.ID, CheckedAt: at(3), Status: "up"},
	)
	want(t, got, http.StatusOK)

	rows, err := e.pool.Query(t.Context(), "SELECT from_status, to_status, at FROM monitor_events WHERE monitor_id = $1 ORDER BY id", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	type event struct {
		from, to string
		at       time.Time
	}
	var events []event
	for rows.Next() {
		var ev event
		if err := rows.Scan(&ev.from, &ev.to, &ev.at); err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	wantEvents := []event{{"pending", "up", at(0)}, {"up", "down", at(2)}, {"down", "up", at(3)}}
	if len(events) != len(wantEvents) {
		t.Fatalf("events %+v, want %+v", events, wantEvents)
	}
	for i, ev := range events {
		if ev.from != wantEvents[i].from || ev.to != wantEvents[i].to || !ev.at.Equal(wantEvents[i].at) {
			t.Errorf("event %d %+v, want %+v", i, ev, wantEvents[i])
		}
	}

	type sent struct {
		by   *string
		next *time.Time
	}
	alert := func(event string, channel int64) sent {
		t.Helper()
		var s sent
		err := e.pool.QueryRow(t.Context(), `SELECT sent_by, next_attempt_at FROM notifications WHERE event = $1 AND channel_id = $2`,
			event, channel).Scan(&s.by, &s.next)
		if err != nil {
			t.Fatalf("%s for channel %d: %v", event, channel, err)
		}
		return s
	}
	if s := alert("monitor_down", ch); s.by == nil || *s.by != loc || s.next != nil {
		t.Errorf("the down alert the agent sent: sent_by %v, next attempt %v", s.by, s.next)
	}
	if s := alert("monitor_down", other); s.by != nil || s.next == nil {
		t.Errorf("the down alert for a channel the agent doesn't alert through: sent_by %v, next attempt %v; want it queued", s.by, s.next)
	}
	if s := alert("monitor_up", ch); s.by != nil || s.next == nil {
		t.Errorf("the up alert: sent_by %v, next attempt %v; want it queued", s.by, s.next)
	}
	if n := e.count("SELECT count(*) FROM check_rollup_backfill WHERE since = $1", at(0)); n != 1 {
		t.Errorf("%d backfills from the oldest result, want 1", n)
	}
}

// An agent that stops calling goes offline after three missed polls: its
// monitors turn pending, not down, and its alert is queued. Its next call
// brings it back online with another alert.
func TestAgentGoesOfflineAndBack(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	ch := e.channel()
	m := admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10), ch)
	want(t, e.sendBatch(credential, 1, sentResult{MonitorID: m.ID, CheckedAt: e.now, Status: "up"}), http.StatusOK)

	e.now = e.now.Add(OfflineAfter - time.Second)
	if err := e.s.MarkOffline(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.agentStatus(a.ID); s != StatusOnline {
		t.Fatalf("agent %s before its third missed poll", s)
	}

	e.now = e.now.Add(2 * time.Second)
	if err := e.s.MarkOffline(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.agentStatus(a.ID); s != StatusOffline {
		t.Fatalf("agent %s after three missed polls, want offline", s)
	}
	if s := e.monitorStatus(m.ID); s != "pending" {
		t.Errorf("monitor %s, want pending", s)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE event = 'agent_offline' AND channel_id = $1 AND payload -> 'agent' ->> 'name' = 'Office'", ch); n != 1 {
		t.Errorf("%d offline alerts, want 1", n)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE event = 'monitor_down'"); n != 0 {
		t.Errorf("%d down alerts, want none", n)
	}

	got := e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil)
	want(t, got, http.StatusOK)
	if s := e.agentStatus(a.ID); s != StatusOnline {
		t.Errorf("agent %s after calling, want online", s)
	}
	if n := e.count("SELECT count(*) FROM notifications WHERE event = 'agent_online'"); n != 1 {
		t.Errorf("%d online alerts, want 1", n)
	}
	// Calling again is no news.
	e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil)
	if n := e.count("SELECT count(*) FROM notifications WHERE event = 'agent_online'"); n != 1 {
		t.Errorf("%d online alerts after another call, want 1", n)
	}
}

// A long poll answers as soon as the agent's monitors change, and with 304
// when the wait runs out.
func TestConfigLongPoll(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { e.s.Run(ctx) })
	t.Cleanup(func() { cancel(); running.Wait() })

	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, credential := e.enrolled(admin, "Office")
	m := admin.addMonitor("Intranet", strconv.FormatInt(a.ID, 10))
	first := decode[agentapi.Config](t, e.agentWith(credential, nil, "").body)
	match := map[string]string{"If-None-Match": `"` + first.Revision + `"`}

	got := e.agentWith(credential, match, "?wait=50ms")
	want(t, got, http.StatusNotModified)

	answered := make(chan answer, 1)
	go func() { answered <- e.agentWith(credential, match, "?wait=60s") }()
	time.Sleep(200 * time.Millisecond) // let the poll start waiting
	want(t, admin.do(http.MethodPatch, "/api/monitors/"+strconv.FormatInt(m.ID, 10), map[string]any{"name": "Intranet 2"}), http.StatusOK)
	select {
	case got := <-answered:
		want(t, got, http.StatusOK)
		next := decode[agentapi.Config](t, got.body)
		if next.Revision == first.Revision || len(next.Monitors) != 1 || next.Monitors[0].Name != "Intranet 2" {
			t.Errorf("config after the change %s", got.raw)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the long poll didn't answer the change")
	}

	got = e.agentWith(credential, nil, "?wait=forever")
	want(t, got, http.StatusBadRequest)
}

// Monitors can only run from an agent that exists, push monitors only from
// the master, and docker monitors only from an agent. Revoking an agent
// moves its monitors to the master.
func TestLocationRules(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	member := e.signUp("ada@example.com", auth.RoleMember)
	a, credential := e.enrolled(admin, "Office")
	loc := strconv.FormatInt(a.ID, 10)
	docker := map[string]any{"name": "Web", "type": "docker", "config": map[string]any{"container": "web"}}

	for _, body := range []map[string]any{
		{"name": "Ghost", "type": "http", "config": map[string]any{"url": "https://example.com"}, "locations": []string{"999"}},
		{"name": "Ghost", "type": "http", "config": map[string]any{"url": "https://example.com"}, "locations": []string{"agent-eu"}},
		{"name": "Cron", "type": "push", "locations": []string{loc}},
		{"name": "Cron", "type": "push", "locations": []string{monitor.LocationMaster, loc}},
		docker, // on the master by default
	} {
		got := member.do(http.MethodPost, "/api/monitors", body)
		want(t, got, http.StatusUnprocessableEntity)
		if fields, _ := got.body["fields"].(map[string]any); fields["locations"] == nil {
			t.Errorf("%v: fields %s", body, got.raw)
		}
	}
	docker["locations"] = []string{loc}
	want(t, member.do(http.MethodPost, "/api/monitors", docker), http.StatusCreated)

	got := member.do(http.MethodGet, "/api/agents", nil)
	want(t, got, http.StatusOK)
	if list := decode[[]Summary](t, got.body["agents"]); len(list) != 1 || list[0].ID != a.ID || list[0].Status != StatusOnline {
		t.Errorf("agents %s", got.raw)
	}

	// A monitor moved to the agent starts over there, pending.
	m := member.addMonitor("Intranet", monitor.LocationMaster)
	path := "/api/monitors/" + strconv.FormatInt(m.ID, 10)
	got = member.do(http.MethodPatch, path, map[string]any{"locations": []string{loc}})
	want(t, got, http.StatusOK)
	if moved := decode[monitor.Monitor](t, got.body["monitor"]); !slices.Equal(moved.Locations, []string{loc}) || moved.Status != "pending" {
		t.Errorf("after the move: locations %q, status %q", moved.Locations, moved.Status)
	}
	want(t, e.sendBatch(credential, 1, sentResult{MonitorID: m.ID, CheckedAt: e.now, Status: "up"}), http.StatusOK)
	if s := e.monitorStatus(m.ID); s != "up" {
		t.Fatalf("monitor %s after the agent's check, want up", s)
	}

	// A monitor that also runs from the master goes on there alone.
	got = member.do(http.MethodPost, "/api/monitors", map[string]any{
		"name": "Both", "type": "http", "config": map[string]any{"url": "https://example.com"},
		"locations": []string{loc, monitor.LocationMaster}, "channel_ids": []int64{},
	})
	want(t, got, http.StatusCreated)
	both := decode[monitor.Monitor](t, got.body["monitor"])
	if !slices.Equal(both.Locations, []string{monitor.LocationMaster, loc}) {
		t.Errorf("locations %q, want master first", both.Locations)
	}

	// Revoking the agent moves the first back to the master, pending
	// again, and takes it out of the second.
	want(t, admin.do(http.MethodDelete, agentPath(a.ID, ""), nil), http.StatusNoContent)
	got = member.do(http.MethodGet, "/api/monitors/"+strconv.FormatInt(m.ID, 10), nil)
	want(t, got, http.StatusOK)
	if moved := decode[monitor.Monitor](t, got.body["monitor"]); !slices.Equal(moved.Locations, []string{monitor.LocationMaster}) || moved.Status != "pending" {
		t.Errorf("after the revoke: locations %q, status %q", moved.Locations, moved.Status)
	}
	got = member.do(http.MethodGet, "/api/monitors/"+strconv.FormatInt(both.ID, 10), nil)
	want(t, got, http.StatusOK)
	if left := decode[monitor.Monitor](t, got.body["monitor"]); !slices.Equal(left.Locations, []string{monitor.LocationMaster}) {
		t.Errorf("after the revoke: locations %q, want only master", left.Locations)
	}
	if n := e.count("SELECT count(*) FROM check_results WHERE monitor_id = $1", m.ID); n != 1 {
		t.Errorf("%d results after the revoke, want the agent's 1", n)
	}
}

// An agent reports its host's containers; every signed-in user can read
// the newest report, to pick a container for a docker monitor.
func TestContainers(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	member := e.signUp("ada@example.com", auth.RoleMember)
	a, credential := e.enrolled(admin, "Office")
	path := "/api/agents/" + strconv.FormatInt(a.ID, 10) + "/containers"
	read := func() Containers {
		t.Helper()
		got := member.do(http.MethodGet, path, nil)
		want(t, got, http.StatusOK)
		return decode[Containers](t, got.body)
	}
	report := func(body any) answer {
		return e.agent(http.MethodPut, agentapi.ContainersPath, credential, "203.0.113.7", body)
	}

	if c := read(); c.Names != nil || c.Error != "" {
		t.Errorf("before a report: %+v, want no names", c)
	}
	want(t, report(agentapi.Containers{Names: []string{"web", "db", "web"}}), http.StatusNoContent)
	if c := read(); !slices.Equal(c.Names, []string{"db", "web"}) || c.Error != "" {
		t.Errorf("after a report: %+v", c)
	}
	want(t, report(agentapi.Containers{Error: "can't reach Docker at /var/run/docker.sock: permission denied"}), http.StatusNoContent)
	if c := read(); c.Names == nil || len(c.Names) != 0 || !strings.Contains(c.Error, "permission denied") {
		t.Errorf("after a failed listing: %+v", c)
	}

	tooMany := make([]string, agentapi.MaxContainers+1)
	for i := range tooMany {
		tooMany[i] = "c" + strconv.Itoa(i)
	}
	for _, names := range [][]string{tooMany, {""}, {strings.Repeat("a", agentapi.MaxContainerName+1)}} {
		want(t, report(agentapi.Containers{Names: names}), http.StatusUnprocessableEntity)
	}
	want(t, report(agentapi.Containers{}), http.StatusNoContent)
	want(t, e.agent(http.MethodPut, agentapi.ContainersPath, "", "203.0.113.7", agentapi.Containers{}), http.StatusUnauthorized)
	want(t, member.do(http.MethodGet, "/api/agents/"+strconv.FormatInt(a.ID+1, 10)+"/containers", nil), http.StatusNotFound)
	want(t, e.send(http.DefaultClient, http.MethodGet, path, nil, nil), http.StatusUnauthorized)
}
