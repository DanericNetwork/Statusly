package monitor

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// pushMonitor creates a push monitor: interval 60 s, grace 30 s.
func (e *env) pushMonitor(fields map[string]any) Monitor {
	e.t.Helper()
	body := map[string]any{"name": "Backup", "type": pushcheck.Type, "config": map[string]any{"grace_seconds": 30}}
	for k, v := range fields {
		body[k] = v
	}
	m := e.create(body)
	if m.PushToken == "" || m.PushURL != "https://status.example.com/api/push/"+m.PushToken {
		e.t.Fatalf("push token %q, URL %q", m.PushToken, m.PushURL)
	}
	return m
}

// push calls a push URL the way a cron job does: no cookies, no CSRF token.
func (e *env) push(method, token, query string) answer {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+"/api/push/"+token+query, http.NoBody)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode, header: res.Header}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

// latencies returns the latency of each result of a monitor, oldest first,
// -1 for none.
func (e *env) latencies(id int64) []int32 {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT coalesce(latency_ms, -1) FROM check_results WHERE monitor_id = $1 ORDER BY id`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []int32
	for rows.Next() {
		var l int32
		if err := rows.Scan(&l); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// A push every minute keeps the monitor up; once they stop, it goes down
// at interval + grace after the last one, and the next push brings it back.
func TestPushHeartbeat(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	wait := 90 * time.Second

	// Not down before it could have been called.
	if l := e.locations(m.ID)[0]; !l.nextRunAt.Equal(e.now.Add(wait)) || m.Status != StatusPending {
		t.Fatalf("new push monitor: %s, location %+v", m.Status, l)
	}
	for range 3 {
		want(t, e.push(http.MethodGet, m.PushToken, ""), http.StatusOK)
		if s := e.status(m.ID); s != StatusUp {
			t.Fatalf("after a push: %s", s)
		}
		if l := e.locations(m.ID)[0]; !l.nextRunAt.Equal(e.now.Add(wait)) {
			t.Fatalf("deadline %v, want %v", l.nextRunAt, e.now.Add(wait))
		}
		e.now = e.now.Add(time.Minute)
		e.drain()
	}

	// The calls stop. Up just before the deadline, down at it.
	last := e.now.Add(-time.Minute)
	e.now = last.Add(wait - time.Second)
	e.drain()
	if s := e.status(m.ID); s != StatusUp {
		t.Fatalf("before the deadline: %s", s)
	}
	e.now = last.Add(wait)
	e.drain()
	if s := e.status(m.ID); s != StatusDown {
		t.Fatalf("at the deadline: %s", s)
	}
	// Then one missed push per interval, not one per drain.
	e.drain()
	e.now = e.now.Add(time.Minute)
	e.drain()
	wantResults := []result{{"up", ""}, {"up", ""}, {"up", ""}, {"down", pushcheck.MissedMessage}, {"down", pushcheck.MissedMessage}}
	if got := e.results(m.ID); len(got) != len(wantResults) || got[3] != wantResults[3] || got[4] != wantResults[4] {
		t.Fatalf("results %v, want %v", got, wantResults)
	}
	// Neither a push without ping nor a missed push measured a latency.
	for _, l := range e.latencies(m.ID) {
		if l != -1 {
			t.Fatalf("latencies %v, want none", e.latencies(m.ID))
		}
	}

	want(t, e.push(http.MethodPost, m.PushToken, "?status=up&msg=back&ping=12.4"), http.StatusOK)
	if s := e.status(m.ID); s != StatusUp {
		t.Fatalf("after the calls resume: %s", s)
	}
	if r := e.results(m.ID); r[len(r)-1] != (result{"up", "back"}) {
		t.Errorf("last result %v", r[len(r)-1])
	}
	if l := e.latencies(m.ID); l[len(l)-1] != 12 {
		t.Errorf("ping recorded as %d ms, want 12", l[len(l)-1])
	}
	wantEvents := []event{{StatusPending, StatusUp, ""}, {StatusUp, StatusDown, pushcheck.MissedMessage}, {StatusDown, StatusUp, "back"}}
	if got := e.events(m.ID); len(got) != len(wantEvents) || got[0] != wantEvents[0] || got[1] != wantEvents[1] || got[2] != wantEvents[2] {
		t.Errorf("events %v, want %v", got, wantEvents)
	}
}

// status=down goes down at once, or after the retries like any failed check.
func TestPushDown(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	want(t, e.push(http.MethodGet, m.PushToken, "?status=down&msg=disk+full"), http.StatusOK)
	if s := e.status(m.ID); s != StatusDown {
		t.Fatalf("after status=down: %s", s)
	}
	if r := e.results(m.ID); len(r) != 1 || r[0] != (result{"down", "disk full"}) {
		t.Errorf("results %v", r)
	}

	patient := e.pushMonitor(map[string]any{"retries": 1})
	want(t, e.push(http.MethodGet, patient.PushToken, "?status=up"), http.StatusOK)
	want(t, e.push(http.MethodGet, patient.PushToken, "?status=DOWN"), http.StatusOK)
	if s := e.status(patient.ID); s != StatusUp {
		t.Fatalf("one down push with retries 1: %s", s)
	}
	want(t, e.push(http.MethodPost, patient.PushToken, "?status=down"), http.StatusOK)
	if s := e.status(patient.ID); s != StatusDown {
		t.Fatalf("two down pushes with retries 1: %s", s)
	}
	if r := e.results(patient.ID); r[len(r)-1] != (result{"down", pushDownMessage}) {
		t.Errorf("a down push without msg: %v", r[len(r)-1])
	}
}

func TestPushRefusals(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	for _, c := range []struct {
		token, query string
		status       int
	}{
		{"UNKNOWNTOKEN", "", http.StatusNotFound},
		{"UNKNOWNTOKEN", "?status=bogus", http.StatusNotFound},
		{strings.Repeat("A", 65), "", http.StatusNotFound},
		{m.PushToken, "?status=bogus", http.StatusBadRequest},
		{m.PushToken, "?ping=-1", http.StatusBadRequest},
		{m.PushToken, "?ping=fast", http.StatusBadRequest},
		{m.PushToken, "?ping=NaN", http.StatusBadRequest},
	} {
		if got := e.push(http.MethodGet, c.token, c.query); got.status != c.status {
			t.Errorf("%s%s: %d, want %d; %v", c.token, c.query, got.status, c.status, got.body)
		}
	}
	if r := e.results(m.ID); len(r) != 0 {
		t.Errorf("refused pushes recorded %v", r)
	}
	// Other methods aren't routed.
	if got := e.push(http.MethodDelete, m.PushToken, ""); got.status != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: %d", got.status)
	}
}

// A paused monitor keeps nothing but answers 200; resuming waits for the
// first deadline instead of going down at once.
func TestPushPaused(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	want(t, e.do(http.MethodPost, path(m, "/pause"), nil), http.StatusOK)
	want(t, e.push(http.MethodGet, m.PushToken, ""), http.StatusOK)
	if r := e.results(m.ID); len(r) != 0 || e.status(m.ID) != StatusPaused {
		t.Fatalf("paused: results %v, status %s", r, e.status(m.ID))
	}
	e.now = e.now.Add(time.Hour)
	want(t, e.do(http.MethodPost, path(m, "/resume"), nil), http.StatusOK)
	if l := e.locations(m.ID)[0]; !l.nextRunAt.Equal(e.now.Add(90 * time.Second)) {
		t.Errorf("resumed deadline %v", l.nextRunAt)
	}
	e.drain()
	if s := e.status(m.ID); s != StatusPending {
		t.Errorf("right after resuming: %s", s)
	}
}

// A new token replaces the old one at once; other types have none.
func TestRegeneratePushToken(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	got := e.do(http.MethodPost, path(m, "/push-token"), nil)
	want(t, got, http.StatusOK)
	renewed := monitorOf(t, got)
	if renewed.PushToken == "" || renewed.PushToken == m.PushToken || !strings.HasSuffix(renewed.PushURL, "/api/push/"+renewed.PushToken) {
		t.Fatalf("renewed token %q, URL %q", renewed.PushToken, renewed.PushURL)
	}
	want(t, e.push(http.MethodGet, m.PushToken, ""), http.StatusNotFound)
	want(t, e.push(http.MethodGet, renewed.PushToken, ""), http.StatusOK)
	if fetched := monitorOf(t, e.do(http.MethodGet, path(m, ""), nil)); fetched.PushToken != renewed.PushToken {
		t.Errorf("GET shows token %q, want %q", fetched.PushToken, renewed.PushToken)
	}

	other := e.create(validMonitor())
	if other.PushToken != "" || other.PushURL != "" {
		t.Errorf("an http-like monitor has push token %q", other.PushToken)
	}
	got = e.do(http.MethodPost, path(other, "/push-token"), nil)
	want(t, got, http.StatusConflict)
	if got.body["code"] != "not_push_monitor" {
		t.Errorf("code %v", got.body["code"])
	}
	want(t, e.do(http.MethodPost, "/api/monitors/999/push-token", nil), http.StatusNotFound)
	// The route needs the CSRF token like every write.
	e.csrf = ""
	want(t, e.do(http.MethodPost, path(m, "/push-token"), nil), http.StatusForbidden)
}

// A monitor that becomes a push monitor gets a token and its first
// deadline; one that stops being one loses its token.
func TestChangeToAndFromPush(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.create(validMonitor())
	e.now = e.now.Add(time.Hour)
	got := e.do(http.MethodPatch, path(m, ""), map[string]any{"type": pushcheck.Type, "config": map[string]any{}})
	want(t, got, http.StatusOK)
	pushed := monitorOf(t, got)
	if pushed.PushToken == "" {
		t.Fatal("no push token after the change")
	}
	// The default grace is 60 s.
	if l := e.locations(m.ID)[0]; !l.nextRunAt.Equal(e.now.Add(2 * time.Minute)) {
		t.Errorf("deadline %v, want %v", l.nextRunAt, e.now.Add(2*time.Minute))
	}
	// An edit that keeps the type keeps the token.
	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"name": "Nightly backup"})
	want(t, got, http.StatusOK)
	if kept := monitorOf(t, got); kept.PushToken != pushed.PushToken {
		t.Errorf("token %q after a rename, want %q", kept.PushToken, pushed.PushToken)
	}

	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"type": "test", "config": map[string]any{"target": "x"}})
	want(t, got, http.StatusOK)
	if back := monitorOf(t, got); back.PushToken != "" || back.PushURL != "" {
		t.Errorf("token %q after leaving push", back.PushToken)
	}
	want(t, e.push(http.MethodGet, pushed.PushToken, ""), http.StatusNotFound)
}

func TestPushConfigValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, c := range []struct {
		config any
		field  string
	}{
		{map[string]any{"grace_seconds": -1}, "config.grace_seconds"},
		{map[string]any{"grace_seconds": 86401}, "config.grace_seconds"},
		{map[string]any{"grace_seconds": "soon"}, "config.grace_seconds"},
		{map[string]any{"grace_seconds": 1.5}, "config.grace_seconds"},
		{map[string]any{"url": "https://example.com"}, "config"},
	} {
		got := e.do(http.MethodPost, "/api/monitors", map[string]any{"name": "Backup", "type": pushcheck.Type, "config": c.config})
		want(t, got, http.StatusUnprocessableEntity)
		if fields, _ := got.body["fields"].(map[string]any); fields[c.field] == nil {
			t.Errorf("%v: fields %v, want %s", c.config, got.body["fields"], c.field)
		}
	}
}

// Past the per-monitor limit a push gets 429 with Retry-After.
func TestPushRateLimit(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	for i := range pushBurstMonitor {
		if got := e.push(http.MethodGet, m.PushToken, ""); got.status != http.StatusOK {
			t.Fatalf("push %d: %d", i+1, got.status)
		}
	}
	got := e.push(http.MethodGet, m.PushToken, "")
	want(t, got, http.StatusTooManyRequests)
	if got.header.Get("Retry-After") == "" || got.body["code"] != "too_many_requests" {
		t.Errorf("Retry-After %q, body %v", got.header.Get("Retry-After"), got.body)
	}
	if n := len(e.results(m.ID)); n != pushBurstMonitor {
		t.Errorf("%d results, want %d", n, pushBurstMonitor)
	}
	// Another monitor has its own limit.
	other := e.pushMonitor(nil)
	want(t, e.push(http.MethodGet, other.PushToken, ""), http.StatusOK)
}

// Past the per-IP limit every push gets 429, even before the token is
// looked up, so guessing tokens is slow.
func TestPushRateLimitPerIP(t *testing.T) {
	e := newEnv(t)
	// No refill during the burst, however slow the requests.
	e.s.pushByIP = ratelimit.New(time.Hour, pushBurstIP)
	for range pushBurstIP {
		want(t, e.push(http.MethodGet, "UNKNOWNTOKEN", ""), http.StatusNotFound)
	}
	want(t, e.push(http.MethodGet, "UNKNOWNTOKEN", ""), http.StatusTooManyRequests)
}

// A missed push that is recorded after a push came in keeps nothing: the
// push moved the deadline, and it stands.
func TestPushDuringMissedCheck(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.pushMonitor(nil)
	want(t, e.push(http.MethodGet, m.PushToken, ""), http.StatusOK)
	e.now = e.now.Add(90 * time.Second)
	claimedAt := e.now
	rows, err := e.s.q.ClaimDueChecks(t.Context(), store.ClaimDueChecksParams{Now: claimedAt, Location: LocationMaster, MaxChecks: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("claim: %v, %v", rows, err)
	}
	e.now = e.now.Add(time.Second)
	want(t, e.push(http.MethodGet, m.PushToken, ""), http.StatusOK)
	missed := check.Result{Status: check.Down, Message: pushcheck.MissedMessage}
	if err := e.worker(1).record(t.Context(), m.ID, claimedAt, missed, nil, true); err != nil {
		t.Fatal(err)
	}
	if r := e.results(m.ID); len(r) != 2 || e.status(m.ID) != StatusUp {
		t.Errorf("results %v, status %s", r, e.status(m.ID))
	}
}
