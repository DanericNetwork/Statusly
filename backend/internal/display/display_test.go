package display

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// env is the display routes and the auth routes on a fresh database, with
// a signed-in admin's browser.
type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *httptest.Server
	s    *Service
	hub  *events.Hub
}

type browser struct {
	e      *env
	client *http.Client
	csrf   string
}

func newEnv(t *testing.T) (*env, *browser) {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	e.hub = events.New(e.pool, discard)
	// UseLive adds the hub's extra channels, which Run only takes up when
	// it starts listening: it must come first.
	s := New(e.pool, discard).UseLive(e.hub)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.hub.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	e.s = s
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), s.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e, e.signUp("ada@example.com", "admin")
}

// signUp makes an account with the role given and signs it in.
func (e *env) signUp(email, role string) *browser {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{e: e, client: &http.Client{Jar: jar}}
	got := b.do(http.MethodGet, "/api/auth/csrf", nil)
	b.csrf = got.body["csrf_token"].(string)
	got = b.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": email, "password": "correct horse battery"})
	want(e.t, got, http.StatusCreated)
	b.csrf = got.body["csrf_token"].(string)
	id := got.body["user"].(map[string]any)["id"]
	if _, err := e.pool.Exec(e.t.Context(), "UPDATE users SET role = $1 WHERE id = $2", role, id); err != nil {
		e.t.Fatal(err)
	}
	return b
}

type answer struct {
	status int
	raw    []byte
	body   map[string]any
}

// do sends a request with b's cookies and CSRF token, the body as JSON.
func (b *browser) do(method, path string, body any) answer {
	t := b.e.t
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, b.e.srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if b.csrf != "" {
		req.Header.Set(auth.CSRFHeader, b.csrf)
	}
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	a := answer{status: res.StatusCode}
	a.raw, _ = io.ReadAll(res.Body)
	_ = json.Unmarshal(a.raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %s", a.status, status, a.raw)
	}
}

func decode(t *testing.T, value any, v any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func displayOf(t *testing.T, a answer) Display {
	t.Helper()
	var d Display
	decode(t, a.body["display"], &d)
	return d
}

func contentsOf(t *testing.T, a answer) Contents {
	t.Helper()
	var c Contents
	decode(t, a.body, &c)
	return c
}

// wantFields checks that a is a 422 with exactly the field errors named.
func wantFields(t *testing.T, a answer, names ...string) {
	t.Helper()
	want(t, a, http.StatusUnprocessableEntity)
	if a.body["error"] != "Check the highlighted fields." {
		t.Errorf("error = %v", a.body["error"])
	}
	got, _ := a.body["fields"].(map[string]any)
	if len(got) != len(names) {
		t.Fatalf("fields = %v, want %v", got, names)
	}
	for _, name := range names {
		if _, ok := got[name]; !ok {
			t.Errorf("fields = %v, missing %q", got, name)
		}
	}
}

func (e *env) monitor(name string) int64 {
	e.t.Helper()
	row, err := store.New(e.pool).CreateMonitor(e.t.Context(), store.CreateMonitorParams{
		Name: name, Type: "http", Config: []byte(`{}`), IntervalSeconds: 60, TimeoutSeconds: 10,
		Tags: []string{}, Confirmation: "quorum", Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return row.ID
}

func (e *env) agent(name string) int64 {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `INSERT INTO agents (name, created_at, updated_at) VALUES ($1, now(), now()) RETURNING id`, name).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func path(id int64, rest string) string {
	return "/api/displays/" + strconv.FormatInt(id, 10) + rest
}

func TestCreateUpdateDelete(t *testing.T) {
	_, b := newEnv(t)

	got := b.do(http.MethodPost, "/api/displays", map[string]any{"name": " Office TV ", "slug": "Office-TV"})
	want(t, got, http.StatusCreated)
	d := displayOf(t, got)
	if d.Name != "Office TV" || d.Slug != "office-tv" {
		t.Errorf("name %q, slug %q", d.Name, d.Slug)
	}
	if d.Template != "overview" || d.Access != "token" || d.Theme != "dark" || d.LowPower || !d.PixelShift || d.DimSchedule != nil ||
		d.Alert != "off" || d.AlertRepeatMinutes != 0 {
		t.Errorf("defaults = %+v", d)
	}

	got = b.do(http.MethodGet, "/api/displays", nil)
	want(t, got, http.StatusOK)
	var list []Display
	decode(t, got.body["displays"], &list)
	if len(list) != 1 || list[0].ID != d.ID {
		t.Fatalf("list = %+v", list)
	}

	got = b.do(http.MethodPatch, path(d.ID, ""), map[string]any{
		"template": "incident_focus", "access": "public", "theme": "light", "low_power": true, "pixel_shift": false,
		"alert": "banner", "alert_repeat_minutes": 15,
		"dim_schedule": map[string]string{"start": "22:00", "end": "07:00", "time_zone": "Europe/Amsterdam"},
	})
	want(t, got, http.StatusOK)
	d = displayOf(t, got)
	if d.Template != "incident_focus" || d.Access != "public" || d.Theme != "light" || !d.LowPower || d.PixelShift ||
		d.Alert != "banner" || d.AlertRepeatMinutes != 15 {
		t.Errorf("updated = %+v", d)
	}
	if d.DimSchedule == nil || *d.DimSchedule != (DimSchedule{Start: "22:00", End: "07:00", TimeZone: "Europe/Amsterdam"}) {
		t.Errorf("dim schedule = %+v", d.DimSchedule)
	}

	// A field left out keeps its value; the schedule too.
	got = b.do(http.MethodPatch, path(d.ID, ""), map[string]any{"name": "Hall"})
	want(t, got, http.StatusOK)
	if d = displayOf(t, got); d.Name != "Hall" || d.DimSchedule == nil || d.Template != "incident_focus" || d.Alert != "banner" || d.AlertRepeatMinutes != 15 {
		t.Errorf("after rename = %+v", d)
	}

	// null turns dimming off.
	got = b.do(http.MethodPatch, path(d.ID, ""), map[string]any{"dim_schedule": nil})
	want(t, got, http.StatusOK)
	if d = displayOf(t, got); d.DimSchedule != nil {
		t.Errorf("dim schedule = %+v, want none", d.DimSchedule)
	}

	want(t, b.do(http.MethodPatch, path(d.ID, ""), map[string]any{}), http.StatusBadRequest)

	want(t, b.do(http.MethodDelete, path(d.ID, ""), nil), http.StatusNoContent)
	want(t, b.do(http.MethodGet, path(d.ID, ""), nil), http.StatusNotFound)
	want(t, b.do(http.MethodDelete, path(d.ID, ""), nil), http.StatusNotFound)
	want(t, b.do(http.MethodPatch, path(d.ID, ""), map[string]any{"name": "x"}), http.StatusNotFound)
	want(t, b.do(http.MethodGet, "/api/displays/abc", nil), http.StatusNotFound)
}

func TestValidation(t *testing.T) {
	_, b := newEnv(t)

	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{}), "name", "slug")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{
		"name": "TV", "slug": "-bad-", "template": "nope", "access": "open", "theme": "auto",
	}), "slug", "template", "access", "theme")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{
		"name": "TV", "slug": "tv", "dim_schedule": map[string]string{"start": "25:00", "end": "7:00", "time_zone": "Mars/Olympus"},
	}), "dim_schedule.start", "dim_schedule.end", "dim_schedule.time_zone")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{
		"name": "TV", "slug": "tv", "dim_schedule": map[string]string{"start": "22:00", "end": "22:00", "time_zone": "UTC"},
	}), "dim_schedule.end")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{"name": "TV", "slug": "T"}), "slug")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{
		"name": "TV", "slug": "tv", "alert": "siren", "alert_repeat_minutes": -1,
	}), "alert", "alert_repeat_minutes")
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{
		"name": "TV", "slug": "tv", "alert_repeat_minutes": 1441,
	}), "alert_repeat_minutes")

	got := b.do(http.MethodPost, "/api/displays", map[string]any{"name": "TV", "slug": "tv"})
	want(t, got, http.StatusCreated)
	first := displayOf(t, got)
	wantFields(t, b.do(http.MethodPost, "/api/displays", map[string]any{"name": "Other", "slug": "tv"}), "slug")

	got = b.do(http.MethodPost, "/api/displays", map[string]any{"name": "Other", "slug": "other"})
	want(t, got, http.StatusCreated)
	second := displayOf(t, got)
	wantFields(t, b.do(http.MethodPatch, path(second.ID, ""), map[string]any{"slug": first.Slug}), "slug")
	wantFields(t, b.do(http.MethodPatch, path(second.ID, ""), map[string]any{"name": " "}), "name")
}

func TestContents(t *testing.T) {
	e, b := newEnv(t)
	web, db, api := e.monitor("Web"), e.monitor("DB"), e.monitor("API")
	edge, core := e.agent("edge"), e.agent("core")

	got := b.do(http.MethodPost, "/api/displays", map[string]any{"name": "TV", "slug": "tv"})
	want(t, got, http.StatusCreated)
	d := displayOf(t, got)

	got = b.do(http.MethodPut, path(d.ID, "/contents"), map[string]any{
		"groups": []map[string]any{
			{"name": " Front ", "monitors": []map[string]any{{"monitor_id": web, "display_name": "Website"}, {"monitor_id": api}}},
			{"name": "", "monitors": []map[string]any{{"monitor_id": db}}},
		},
		"servers": []map[string]any{{"agent_id": core}, {"agent_id": edge}},
	})
	want(t, got, http.StatusOK)
	c := contentsOf(t, got)
	if len(c.Groups) != 2 || c.Groups[0].Name != "Front" || len(c.Groups[0].Monitors) != 2 || c.Groups[1].Monitors[0].MonitorID != db {
		t.Fatalf("groups = %+v", c.Groups)
	}
	if m := c.Groups[0].Monitors[0]; m.MonitorID != web || m.DisplayName == nil || *m.DisplayName != "Website" || m.MonitorName != "Web" {
		t.Errorf("first monitor = %+v", m)
	}
	if len(c.Servers) != 2 || c.Servers[0] != (Server{AgentID: core, AgentName: "core"}) || c.Servers[1].AgentID != edge {
		t.Errorf("servers = %+v", c.Servers)
	}

	got = b.do(http.MethodGet, path(d.ID, ""), nil)
	want(t, got, http.StatusOK)
	var again Contents
	decode(t, map[string]any{"groups": got.body["groups"], "servers": got.body["servers"]}, &again)
	if len(again.Groups) != 2 || len(again.Servers) != 2 {
		t.Errorf("GET contents = %+v", again)
	}

	// Deleting a monitor or a server removes it from the display.
	if _, err := e.pool.Exec(t.Context(), "DELETE FROM monitors WHERE id = $1", web); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), "DELETE FROM agents WHERE id = $1", core); err != nil {
		t.Fatal(err)
	}
	got = b.do(http.MethodGet, path(d.ID, ""), nil)
	decode(t, map[string]any{"groups": got.body["groups"], "servers": got.body["servers"]}, &again)
	if len(again.Groups[0].Monitors) != 1 || again.Groups[0].Monitors[0].MonitorID != api {
		t.Errorf("groups after delete = %+v", again.Groups)
	}
	if len(again.Servers) != 1 || again.Servers[0].AgentID != edge {
		t.Errorf("servers after delete = %+v", again.Servers)
	}

	// Refused contents leave the old ones as they were.
	wantFields(t, b.do(http.MethodPut, path(d.ID, "/contents"), map[string]any{
		"groups":  []map[string]any{{"name": "", "monitors": []map[string]any{{"monitor_id": api}, {"monitor_id": api}, {"monitor_id": web}}}},
		"servers": []map[string]any{{"agent_id": edge}, {"agent_id": edge}},
	}), "groups.0.monitors.1.monitor_id", "servers.1.agent_id")
	wantFields(t, b.do(http.MethodPut, path(d.ID, "/contents"), map[string]any{
		"groups":  []map[string]any{{"name": "", "monitors": []map[string]any{{"monitor_id": web}}}},
		"servers": []map[string]any{{"agent_id": core}},
	}), "groups.0.monitors.0.monitor_id", "servers.0.agent_id")
	got = b.do(http.MethodGet, path(d.ID, ""), nil)
	decode(t, map[string]any{"groups": got.body["groups"], "servers": got.body["servers"]}, &again)
	if len(again.Groups) != 2 || len(again.Servers) != 1 {
		t.Errorf("contents after refused save = %+v", again)
	}

	want(t, b.do(http.MethodPut, path(d.ID, "/contents"), map[string]any{"groups": []any{}}), http.StatusBadRequest)

	got = b.do(http.MethodPut, path(d.ID, "/contents"), map[string]any{"groups": []any{}, "servers": []any{}})
	want(t, got, http.StatusOK)
	if c = contentsOf(t, got); len(c.Groups) != 0 || len(c.Servers) != 0 {
		t.Errorf("emptied contents = %+v", c)
	}
	want(t, b.do(http.MethodPut, path(d.ID+100, "/contents"), map[string]any{"groups": []any{}, "servers": []any{}}), http.StatusNotFound)
}

func TestAdminsOnly(t *testing.T) {
	e, _ := newEnv(t)
	member := e.signUp("bob@example.com", "member")
	want(t, member.do(http.MethodGet, "/api/displays", nil), http.StatusForbidden)
	want(t, member.do(http.MethodPost, "/api/displays", map[string]any{"name": "TV", "slug": "tv"}), http.StatusForbidden)
}

func TestScheduleInput(t *testing.T) {
	for _, tc := range []struct {
		body    string
		set     bool
		cleared bool
	}{
		{`{}`, false, false},
		{`{"dim_schedule": null}`, true, true},
		{`{"dim_schedule": {"start": "22:00", "end": "06:00", "time_zone": "UTC"}}`, true, false},
	} {
		var in input
		if err := json.Unmarshal([]byte(tc.body), &in); err != nil {
			t.Fatal(err)
		}
		if in.DimSchedule.set != tc.set || (in.DimSchedule.value == nil) != (tc.cleared || !tc.set) {
			t.Errorf("%s: %+v", tc.body, in.DimSchedule)
		}
		if tc.set == in.empty() {
			t.Errorf("%s: empty() = %v", tc.body, in.empty())
		}
	}
}
