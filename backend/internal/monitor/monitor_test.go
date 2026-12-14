package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

// testPublicURL is the site's address in the tests, the base of push URLs.
const testPublicURL = "https://status.example.com/"

// testChecker is the monitor type the tests register: its config needs a
// non-empty "target" string. Check calls answer with the target, or is up
// without one.
type testChecker struct {
	answer func(ctx context.Context, target string) check.Result
}

type testConfig struct {
	Target string `json:"target"`
}

func (*testChecker) Validate(config json.RawMessage) error {
	var c testConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return fmt.Errorf("check the settings: %w", err)
	}
	if c.Target == "" {
		return check.FieldErrors{"target": "Enter a target."}
	}
	return nil
}

func (c *testChecker) Check(ctx context.Context, config json.RawMessage) check.Result {
	var cfg testConfig
	_ = json.Unmarshal(config, &cfg)
	if c.answer == nil {
		return check.Result{Status: check.Up}
	}
	return c.answer(ctx, cfg.Target)
}

// hostChecker is a testChecker that checks the server it runs on, so its
// monitors run only from an agent (check.AgentOnly).
type hostChecker struct{ testChecker }

func (*hostChecker) AgentOnly() {}

// env is the monitor routes and the auth routes on a fresh database, with a
// signed-in browser and a fixed clock.
type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	s       *Service
	checker *testChecker
	host    *hostChecker
	secrets *secretChecker
	srv     *httptest.Server
	client  *http.Client
	csrf    string
	now     time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t), checker: &testChecker{}, host: &hostChecker{}, secrets: &secretChecker{}, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	checks := check.NewRegistry()
	checks.Register("test", e.checker)
	checks.Register("host", e.host)
	checks.Register("secret", e.secrets)
	checks.Register(pushcheck.Type, pushcheck.New())
	checks.Register(servercheck.Type, servercheck.New("", ""))
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	e.s = New(e.pool, checks, box, func() string { return testPublicURL }, discard)
	e.s.now = func() time.Time { return e.now }

	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), e.s.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{Jar: jar}
	return e
}

// signIn signs up a member in e's browser and keeps its CSRF token.
func (e *env) signIn() {
	e.t.Helper()
	got := e.do(http.MethodGet, "/api/auth/csrf", nil)
	want(e.t, got, http.StatusOK)
	e.csrf = got.body["csrf_token"].(string)
	got = e.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": "ada@example.com", "password": "correct horse battery"})
	want(e.t, got, http.StatusCreated)
	e.csrf = got.body["csrf_token"].(string)
}

type answer struct {
	status int
	body   map[string]any
	header http.Header
}

// do sends a request with e's cookies and CSRF token. A string body is sent
// as is, anything else as JSON.
func (e *env) do(method, path string, body any) answer {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if e.csrf != "" {
		req.Header.Set(auth.CSRFHeader, e.csrf)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %v", a.status, status, a.body)
	}
}

// monitorOf decodes the "monitor" of an answer.
func monitorOf(t *testing.T, a answer) Monitor {
	t.Helper()
	raw, err := json.Marshal(a.body["monitor"])
	if err != nil {
		t.Fatal(err)
	}
	var m Monitor
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("monitor %s: %v", raw, err)
	}
	return m
}

func (e *env) create(body map[string]any) Monitor {
	e.t.Helper()
	got := e.do(http.MethodPost, "/api/monitors", body)
	want(e.t, got, http.StatusCreated)
	return monitorOf(e.t, got)
}

func validMonitor() map[string]any {
	return map[string]any{"name": "Website", "type": "test", "config": map[string]any{"target": "https://example.com"}}
}

func path(m Monitor, suffix string) string { return fmt.Sprintf("/api/monitors/%d%s", m.ID, suffix) }

type location struct {
	location  string
	nextRunAt time.Time
	status    string
	failures  int32
}

func (e *env) locations(id int64) []location {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT location, next_run_at, status, failures FROM monitor_locations WHERE monitor_id = $1 ORDER BY location`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []location
	for rows.Next() {
		var l location
		if err := rows.Scan(&l.location, &l.nextRunAt, &l.status, &l.failures); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestCRUD(t *testing.T) {
	e := newEnv(t)
	e.signIn()

	m := e.create(map[string]any{
		"name": "  Website  ", "type": "test", "config": map[string]any{"target": "https://example.com"},
		"tags": []string{" prod ", "web", "prod", ""},
	})
	if m.Name != "Website" || m.Type != "test" || m.Status != StatusPending || m.Paused ||
		m.IntervalSeconds != DefaultInterval || m.TimeoutSeconds != DefaultTimeout || m.Retries != 0 ||
		!m.StatusSince.Equal(e.now) || !m.CreatedAt.Equal(e.now) {
		t.Errorf("created %+v", m)
	}
	if got := strings.Join(m.Tags, ","); got != "prod,web" {
		t.Errorf("tags = %q, want prod,web", got)
	}
	if string(m.Config) != `{"target":"https://example.com"}` {
		t.Errorf("config = %s", m.Config)
	}
	// One master location, due at once.
	if locs := e.locations(m.ID); len(locs) != 1 || locs[0].location != LocationMaster ||
		!locs[0].nextRunAt.Equal(e.now) || locs[0].status != StatusPending || locs[0].failures != 0 {
		t.Errorf("locations %+v", locs)
	}

	other := e.create(map[string]any{"name": "API", "type": "test", "config": map[string]any{"target": "x"}})
	got := e.do(http.MethodGet, "/api/monitors", nil)
	want(t, got, http.StatusOK)
	list, _ := got.body["monitors"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "API" || list[1].(map[string]any)["name"] != "Website" {
		t.Errorf("list %v, want API then Website", got.body)
	}

	got = e.do(http.MethodGet, path(m, ""), nil)
	want(t, got, http.StatusOK)
	if monitorOf(t, got).Name != "Website" {
		t.Errorf("get %v", got.body)
	}

	// A PATCH changes what it sends and keeps the rest.
	e.now = e.now.Add(time.Minute)
	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"name": "Homepage", "interval_seconds": 120, "retries": 2})
	want(t, got, http.StatusOK)
	updated := monitorOf(t, got)
	if updated.Name != "Homepage" || updated.IntervalSeconds != 120 || updated.Retries != 2 ||
		updated.TimeoutSeconds != DefaultTimeout || string(updated.Config) != string(m.Config) ||
		len(updated.Tags) != 2 || !updated.UpdatedAt.Equal(e.now) || !updated.CreatedAt.Equal(m.CreatedAt) {
		t.Errorf("updated %+v", updated)
	}

	want(t, e.do(http.MethodDelete, path(m, ""), nil), http.StatusNoContent)
	want(t, e.do(http.MethodGet, path(m, ""), nil), http.StatusNotFound)
	if locs := e.locations(m.ID); len(locs) != 0 {
		t.Errorf("locations left after delete: %+v", locs)
	}
	want(t, e.do(http.MethodGet, path(other, ""), nil), http.StatusOK)
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()

	with := func(changes map[string]any) map[string]any {
		body := validMonitor()
		for k, v := range changes {
			if v == nil {
				delete(body, k)
			} else {
				body[k] = v
			}
		}
		return body
	}
	tooManyTags := make([]string, MaxTags+1)
	for i := range tooManyTags {
		tooManyTags[i] = fmt.Sprintf("tag%d", i)
	}
	tooManyLocations := []string{LocationMaster}
	for i := range MaxLocations {
		tooManyLocations = append(tooManyLocations, strconv.Itoa(i+1))
	}
	tests := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"no name", with(map[string]any{"name": nil}), "name"},
		{"blank name", with(map[string]any{"name": "   "}), "name"},
		{"long name", with(map[string]any{"name": strings.Repeat("x", MaxNameLength+1)}), "name"},
		{"no type", with(map[string]any{"type": nil}), "type"},
		{"unknown type", with(map[string]any{"type": "carrier-pigeon"}), "type"},
		{"config not an object", with(map[string]any{"config": []string{"x"}}), "config"},
		{"config setting missing", with(map[string]any{"config": map[string]any{}}), "config.target"},
		{"config setting of the wrong kind", with(map[string]any{"config": map[string]any{"target": 5}}), "config"},
		{"interval too short", with(map[string]any{"interval_seconds": MinInterval - 1}), "interval_seconds"},
		{"interval too long", with(map[string]any{"interval_seconds": MaxInterval + 1}), "interval_seconds"},
		{"timeout equals interval", with(map[string]any{"interval_seconds": 30, "timeout_seconds": 30}), "timeout_seconds"},
		{"zero timeout", with(map[string]any{"interval_seconds": 20, "timeout_seconds": 0}), "timeout_seconds"},
		{"negative retries", with(map[string]any{"retries": -1}), "retries"},
		{"too many retries", with(map[string]any{"retries": MaxRetries + 1}), "retries"},
		{"too many tags", with(map[string]any{"tags": tooManyTags}), "tags"},
		{"long tag", with(map[string]any{"tags": []string{strings.Repeat("x", MaxTagLength+1)}}), "tags"},
		{"no locations", with(map[string]any{"locations": []string{}}), "locations"},
		{"blank location", with(map[string]any{"locations": []string{" "}}), "locations"},
		{"not a location", with(map[string]any{"locations": []string{LocationMaster, "agent-eu"}}), "locations"},
		{"too many locations", with(map[string]any{"locations": tooManyLocations}), "locations"},
		{"unknown rule", with(map[string]any{"confirmation": "most"}), "confirmation"},
		{"public url not a web address", with(map[string]any{"public_url": "example.com"}), "public_url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPost, "/api/monitors", tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			fields, _ := got.body["fields"].(map[string]any)
			if _, ok := fields[tt.field]; !ok || len(fields) != 1 {
				t.Errorf("fields = %v, want only %q", fields, tt.field)
			}
		})
	}

	// The limits themselves are fine.
	e.create(with(map[string]any{"interval_seconds": MinInterval, "timeout_seconds": MinInterval - 1, "retries": MaxRetries}))
	e.create(with(map[string]any{"interval_seconds": MaxInterval, "tags": tooManyTags[:MaxTags]}))

	want(t, e.do(http.MethodPost, "/api/monitors", "{"), http.StatusBadRequest)
	want(t, e.do(http.MethodPost, "/api/monitors", `{"name": "x", "type": "test", "interval_seconds": 1e10}`), http.StatusBadRequest)

	got := e.do(http.MethodGet, "/api/monitors", nil)
	if list, _ := got.body["monitors"].([]any); len(list) != 2 {
		t.Errorf("stored %d monitors, want only the 2 valid ones", len(list))
	}
}

func TestUpdateValidation(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.create(validMonitor())

	tests := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"unknown type", map[string]any{"type": "carrier-pigeon"}, "type"},
		{"invalid config", map[string]any{"config": map[string]any{"target": ""}}, "config.target"},
		// The kept timeout (10) is no shorter than the new interval.
		{"interval below the kept timeout", map[string]any{"interval_seconds": 20, "timeout_seconds": 25}, "timeout_seconds"},
		{"blank name", map[string]any{"name": ""}, "name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPatch, path(m, ""), tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if fields, _ := got.body["fields"].(map[string]any); fields[tt.field] == nil {
				t.Errorf("fields = %v, want %q", fields, tt.field)
			}
		})
	}
	want(t, e.do(http.MethodPatch, path(m, ""), map[string]any{}), http.StatusBadRequest)
	want(t, e.do(http.MethodPatch, path(m, ""), map[string]any{"config": nil}), http.StatusBadRequest)

	got := e.do(http.MethodGet, path(m, ""), nil)
	if after := monitorOf(t, got); after.Name != m.Name || after.Type != m.Type ||
		after.IntervalSeconds != m.IntervalSeconds || string(after.Config) != string(m.Config) {
		t.Errorf("a refused PATCH changed the monitor: %+v", after)
	}
}

func TestUnknownMonitor(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	for _, id := range []string{"999", "0", "abc"} {
		for _, r := range []struct{ method, suffix string }{
			{http.MethodGet, ""},
			{http.MethodPatch, ""},
			{http.MethodDelete, ""},
			{http.MethodPost, "/pause"},
			{http.MethodPost, "/resume"},
		} {
			got := e.do(r.method, "/api/monitors/"+id+r.suffix, map[string]any{"name": "x"})
			if got.status != http.StatusNotFound {
				t.Errorf("%s %s: status %d, want 404", r.method, id+r.suffix, got.status)
			}
		}
	}
}

func TestPauseResume(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.create(validMonitor())
	// As if the engine had seen it fail twice.
	_, err := e.pool.Exec(t.Context(),
		`UPDATE monitor_locations SET status = 'down', failures = 2, next_run_at = $2 WHERE monitor_id = $1`,
		m.ID, e.now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE monitors SET status = 'down' WHERE id = $1`, m.ID); err != nil {
		t.Fatal(err)
	}

	e.now = e.now.Add(time.Minute)
	got := e.do(http.MethodPost, path(m, "/pause"), nil)
	want(t, got, http.StatusOK)
	if p := monitorOf(t, got); !p.Paused || p.Status != StatusPaused || !p.StatusSince.Equal(e.now) {
		t.Errorf("paused %+v", p)
	}
	pausedAt := e.now

	// Pausing again changes nothing.
	e.now = e.now.Add(time.Minute)
	got = e.do(http.MethodPost, path(m, "/pause"), nil)
	want(t, got, http.StatusOK)
	if p := monitorOf(t, got); !p.StatusSince.Equal(pausedAt) {
		t.Errorf("second pause moved status_since to %v", p.StatusSince)
	}

	e.now = e.now.Add(time.Minute)
	got = e.do(http.MethodPost, path(m, "/resume"), nil)
	want(t, got, http.StatusOK)
	if r := monitorOf(t, got); r.Paused || r.Status != StatusPending || !r.StatusSince.Equal(e.now) {
		t.Errorf("resumed %+v", r)
	}
	// It starts over: due at once, with no failures counted.
	if locs := e.locations(m.ID); len(locs) != 1 || locs[0].status != StatusPending ||
		locs[0].failures != 0 || !locs[0].nextRunAt.Equal(e.now) {
		t.Errorf("locations after resume %+v", locs)
	}
	want(t, e.do(http.MethodPost, path(m, "/resume"), nil), http.StatusOK)

	rows, err := e.pool.Query(t.Context(),
		`SELECT from_status || '>' || to_status FROM monitor_events WHERE monitor_id = $1 ORDER BY at, id`, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		events = append(events, s)
	}
	if got := strings.Join(events, ","); got != "down>paused,paused>pending" {
		t.Errorf("events %q, want down>paused,paused>pending", got)
	}
}

// A shorter interval applies from now, not only once the old one ends.
func TestShorterIntervalAppliesNow(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	body := validMonitor()
	body["interval_seconds"] = 3600
	m := e.create(body)
	if _, err := e.pool.Exec(t.Context(), `UPDATE monitor_locations SET next_run_at = $2 WHERE monitor_id = $1`,
		m.ID, e.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	want(t, e.do(http.MethodPatch, path(m, ""), map[string]any{"interval_seconds": 60}), http.StatusOK)
	if locs := e.locations(m.ID); !locs[0].nextRunAt.Equal(e.now.Add(time.Minute)) {
		t.Errorf("next run %v, want %v", locs[0].nextRunAt, e.now.Add(time.Minute))
	}
	// A longer one waits for the run that is already due.
	want(t, e.do(http.MethodPatch, path(m, ""), map[string]any{"interval_seconds": 600}), http.StatusOK)
	if locs := e.locations(m.ID); !locs[0].nextRunAt.Equal(e.now.Add(time.Minute)) {
		t.Errorf("next run %v, want it kept at %v", locs[0].nextRunAt, e.now.Add(time.Minute))
	}
}

// Every write wakes the check engine on commit; a refused one doesn't.
func TestWritesNotify(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "LISTEN monitors_changed"); err != nil {
		t.Fatal(err)
	}
	next := func() string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return ""
		}
		return n.Payload
	}

	m := e.create(validMonitor())
	id := fmt.Sprint(m.ID)
	if got := next(); got != id {
		t.Errorf("create: notified %q, want %q", got, id)
	}
	for _, r := range []struct{ method, suffix string }{
		{http.MethodPatch, ""},
		{http.MethodPost, "/pause"},
		{http.MethodPost, "/resume"},
		{http.MethodDelete, ""},
	} {
		want(t, e.do(r.method, path(m, r.suffix), map[string]any{"name": "Renamed"}), map[string]int{
			http.MethodPatch: http.StatusOK, http.MethodPost: http.StatusOK, http.MethodDelete: http.StatusNoContent,
		}[r.method])
		if got := next(); got != id {
			t.Errorf("%s %s: notified %q, want %q", r.method, r.suffix, got, id)
		}
	}

	m = e.create(validMonitor())
	next()
	want(t, e.do(http.MethodPatch, path(m, ""), map[string]any{"type": "carrier-pigeon"}), http.StatusUnprocessableEntity)
	want(t, e.do(http.MethodPost, path(m, "/resume"), nil), http.StatusOK) // not paused: no change
	if got := next(); got != "" {
		t.Errorf("notified %q without a change", got)
	}
}

// Pausing and resuming announce the status change like the check engine
// does, so open pages show it; a change that changes nothing doesn't.
func TestPauseResumeNotifyState(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.create(validMonitor())
	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "LISTEN monitor_state"); err != nil {
		t.Fatal(err)
	}
	next := func() string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return ""
		}
		return n.Payload
	}

	want(t, e.do(http.MethodPost, path(m, "/pause"), nil), http.StatusOK)
	at := e.now.Format(time.RFC3339)
	if got, w := next(), fmt.Sprintf(`{"monitor_id":%d,"from":"pending","to":"paused","at":%q,"message":""}`, m.ID, at); got != w {
		t.Errorf("pause: notified %s, want %s", got, w)
	}
	want(t, e.do(http.MethodPost, path(m, "/pause"), nil), http.StatusOK)
	want(t, e.do(http.MethodPost, path(m, "/resume"), nil), http.StatusOK)
	if got, w := next(), fmt.Sprintf(`{"monitor_id":%d,"from":"paused","to":"pending","at":%q,"message":""}`, m.ID, at); got != w {
		t.Errorf("resume: notified %s, want %s", got, w)
	}
	if got := next(); got != "" {
		t.Errorf("notified %s for a pause that changed nothing", got)
	}
}

func TestMonitorsNeedSignInAndCSRF(t *testing.T) {
	e := newEnv(t)
	want(t, e.do(http.MethodGet, "/api/monitors", nil), http.StatusUnauthorized)
	e.signIn()
	e.csrf = ""
	got := e.do(http.MethodPost, "/api/monitors", validMonitor())
	want(t, got, http.StatusForbidden)
	if got.body["code"] != "csrf_invalid" {
		t.Errorf("code %v, want csrf_invalid", got.body["code"])
	}
}
