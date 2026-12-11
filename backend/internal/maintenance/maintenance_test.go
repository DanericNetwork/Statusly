package maintenance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

// env is the maintenance routes and the auth routes on a fresh database,
// with a signed-in browser and a fixed clock: Friday 11 December 2026,
// 12:00 UTC (13:00 in Amsterdam).
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	s      *Service
	srv    *httptest.Server
	client *http.Client
	csrf   string
	now    time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t), now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	e.s = New(e.pool, Config{TimeZone: func() string { return "Europe/Amsterdam" }, Logger: discard})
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

	got := e.do(http.MethodGet, "/api/auth/csrf", nil)
	want(t, got, http.StatusOK)
	e.csrf = got.body["csrf_token"].(string)
	got = e.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": "ada@example.com", "password": "correct horse battery"})
	want(t, got, http.StatusCreated)
	e.csrf = got.body["csrf_token"].(string)
	return e
}

type answer struct {
	status int
	raw    []byte
	body   map[string]any
}

// do sends a request with e's cookies and CSRF token, the body as JSON.
func (e *env) do(method, path string, body any) answer {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set(auth.CSRFHeader, e.csrf)
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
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

func windowOf(t *testing.T, a answer) Window {
	t.Helper()
	raw, _ := json.Marshal(a.body["window"])
	var w Window
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return w
}

func (e *env) create(body map[string]any) Window {
	e.t.Helper()
	got := e.do(http.MethodPost, "/api/maintenance", body)
	want(e.t, got, http.StatusCreated)
	return windowOf(e.t, got)
}

func windowPath(id int64, suffix string) string {
	return fmt.Sprintf("/api/maintenance/%d%s", id, suffix)
}

// monitor stores an up monitor that runs from location and returns its id.
func (e *env) monitor(name, location string) int64 {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `
		INSERT INTO monitors (name, type, config, interval_seconds, timeout_seconds, retries, status, status_since, created_at, updated_at)
		VALUES ($1, 'http', '{}', 60, 10, 0, 'up', $2, $2, $2) RETURNING id`, name, e.now).Scan(&id)
	if err == nil {
		_, err = e.pool.Exec(e.t.Context(), `INSERT INTO monitor_locations (monitor_id, location, next_run_at) VALUES ($1, $2, $3)`,
			id, location, e.now)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// channel stores an enabled webhook channel linked to the monitors.
func (e *env) channel(monitors ...int64) int64 {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `
		INSERT INTO notification_channels (name, type, config, created_at, updated_at)
		VALUES ('Hook', 'webhook', '{"url": "https://hooks.example.com"}', $1, $1) RETURNING id`, e.now).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, m := range monitors {
		if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO monitor_channels (monitor_id, channel_id) VALUES ($1, $2)`, m, id); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

func (e *env) status(id int64) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT status FROM monitors WHERE id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// notifications lists the events queued, oldest first.
func (e *env) notifications() []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT event || ' ' || (payload -> 'maintenance' ->> 'title') FROM notifications ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// apply applies the windows at e's clock and returns when they change next.
func (e *env) apply() time.Time {
	e.t.Helper()
	next, err := e.s.Apply(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return next
}

// A window covers its monitors and every monitor of its locations while
// it is in effect: they enter maintenance at its start and leave at its
// end. A window that asks for it announces its start and end once, to the
// channels of the monitors it covers.
func TestApplyWindows(t *testing.T) {
	e := newEnv(t)
	direct := e.monitor("api", "master")
	viaAgent := e.monitor("nas", "agent-1")
	other := e.monitor("web", "master")
	e.channel(direct, viaAgent)

	// Saturday 12 December 2026, 02:00–03:00 in Amsterdam (01:00–02:00 UTC).
	w := e.create(map[string]any{
		"title": "Upgrade", "recurrence": "once", "starts_at": "2026-12-12T02:00", "ends_at": "2026-12-12T03:00",
		"monitor_ids": []int64{direct}, "locations": []string{"agent-1"}, "notify": true,
	})
	if w.State != StateUpcoming || w.Next == nil || !w.Next.StartsAt.Equal(time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)) {
		t.Fatalf("new window %+v, want upcoming at 01:00 UTC", w)
	}
	if next := e.apply(); !next.Equal(w.Next.StartsAt) {
		t.Errorf("next change %v, want the start %v", next, w.Next.StartsAt)
	}

	e.now = w.Next.StartsAt
	if next := e.apply(); !next.Equal(w.Next.EndsAt) {
		t.Errorf("next change %v, want the end %v", next, w.Next.EndsAt)
	}
	e.apply() // nothing new
	for id, want := range map[int64]string{direct: "maintenance", viaAgent: "maintenance", other: "up"} {
		if got := e.status(id); got != want {
			t.Errorf("monitor %d is %s, want %s", id, got, want)
		}
	}
	got := e.do(http.MethodGet, windowPath(w.ID, ""), nil)
	want(t, got, http.StatusOK)
	if w := windowOf(t, got); w.State != StateActive || w.Current == nil {
		t.Errorf("window in effect %+v, want active", w)
	}

	e.now = e.now.Add(time.Hour)
	if next := e.apply(); !next.IsZero() {
		t.Errorf("next change %v after the only occurrence, want none", next)
	}
	for _, id := range []int64{direct, viaAgent} {
		if got := e.status(id); got != "pending" {
			t.Errorf("monitor %d is %s after maintenance, want pending (no checks yet)", id, got)
		}
	}
	if got, want := fmt.Sprint(e.notifications()), "[maintenance_started Upgrade maintenance_ended Upgrade]"; got != want {
		t.Errorf("notifications %s, want %s", got, want)
	}
	got = e.do(http.MethodGet, "/api/maintenance", nil)
	want(t, got, http.StatusOK)
	if s := fmt.Sprint(got.body["locations"]); s != "[map[location:agent-1 monitors:1] map[location:master monitors:2]]" {
		t.Errorf("locations %s", s)
	}
}

// "End now" ends the occurrence in effect: its monitors leave at once. A
// one-off window is then past; a recurring one waits for its next day. A
// window not in effect answers 409.
func TestEndNow(t *testing.T) {
	e := newEnv(t)
	m := e.monitor("api", "master")
	once := e.create(map[string]any{
		"title": "Now", "starts_at": "2026-12-11T12:30", "duration_minutes": 120, "monitor_ids": []int64{m},
	})
	daily := e.create(map[string]any{
		"title": "Nightly", "recurrence": "daily", "starts_at": "2026-12-01T13:00", "duration_minutes": 30,
		"locations": []string{"master"},
	})
	if e.status(m) != "maintenance" || once.State != StateActive || daily.State != StateActive {
		t.Fatalf("monitor %s, windows %s and %s; want maintenance and both active", e.status(m), once.State, daily.State)
	}

	got := e.do(http.MethodPost, windowPath(once.ID, "/end-now"), nil)
	want(t, got, http.StatusOK)
	if w := windowOf(t, got); w.State != StatePast || w.Current != nil {
		t.Errorf("ended one-off window %+v, want past", w)
	}
	if e.status(m) != "maintenance" {
		t.Errorf("monitor %s while the daily window is in effect, want maintenance", e.status(m))
	}
	got = e.do(http.MethodPost, windowPath(daily.ID, "/end-now"), nil)
	want(t, got, http.StatusOK)
	w := windowOf(t, got)
	if w.State != StateUpcoming || w.Next == nil || !w.Next.StartsAt.Equal(time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("ended daily window %+v, want upcoming tomorrow at 12:00 UTC", w)
	}
	if e.status(m) != "pending" {
		t.Errorf("monitor %s after both ended, want pending", e.status(m))
	}

	got = e.do(http.MethodPost, windowPath(daily.ID, "/end-now"), nil)
	want(t, got, http.StatusConflict)
	if got.body["code"] != "not_active" {
		t.Errorf("answer %s, want code not_active", got.raw)
	}
	want(t, e.do(http.MethodPost, windowPath(999, "/end-now"), nil), http.StatusNotFound)

	// Tomorrow's occurrence counts again.
	e.now = time.Date(2026, 12, 12, 12, 10, 0, 0, time.UTC)
	e.apply()
	if e.status(m) != "maintenance" {
		t.Errorf("monitor %s in the next occurrence, want maintenance", e.status(m))
	}
}

// Deleting a window in effect, or turning it off, ends it: an
// announced start gets its end, and the monitors leave.
func TestRemoveAndDisable(t *testing.T) {
	e := newEnv(t)
	m := e.monitor("api", "master")
	e.channel(m)
	body := map[string]any{"title": "Work", "starts_at": "2026-12-11T12:00", "duration_minutes": 120, "monitor_ids": []int64{m}, "notify": true}
	first := e.create(body)
	want(t, e.do(http.MethodDelete, windowPath(first.ID, ""), nil), http.StatusNoContent)
	if e.status(m) != "pending" {
		t.Errorf("monitor %s after deleting the window, want pending", e.status(m))
	}
	want(t, e.do(http.MethodGet, windowPath(first.ID, ""), nil), http.StatusNotFound)

	second := e.create(body)
	got := e.do(http.MethodPatch, windowPath(second.ID, ""), map[string]any{"enabled": false})
	want(t, got, http.StatusOK)
	if w := windowOf(t, got); w.State != StateDisabled || w.Current != nil || w.Next != nil {
		t.Errorf("turned off %+v, want disabled", w)
	}
	if e.status(m) != "pending" {
		t.Errorf("monitor %s after turning the window off, want pending", e.status(m))
	}
	want := "[maintenance_started Work maintenance_ended Work maintenance_started Work maintenance_ended Work]"
	if got := fmt.Sprint(e.notifications()); got != want {
		t.Errorf("notifications %s, want %s", got, want)
	}
}

func TestCreateDefaultsAndUpdate(t *testing.T) {
	e := newEnv(t)
	m := e.monitor("api", "master")

	w := e.create(map[string]any{"title": " Patch day ", "recurrence": "weekly", "starts_at": "2026-12-13T02:00", "monitor_ids": []int64{m}})
	if w.Title != "Patch day" || w.TimeZone != "Europe/Amsterdam" || w.DurationMinutes != DefaultDuration || w.EndsAt != "2026-12-13T03:00" ||
		fmt.Sprint(w.Weekdays) != "[0]" || w.DayOfMonth != nil || !w.Enabled || w.Notify || fmt.Sprint(w.MonitorIDs) != fmt.Sprint([]int64{m}) {
		t.Errorf("weekly window %+v, want the defaults and Sunday from the start", w)
	}

	got := e.do(http.MethodPatch, windowPath(w.ID, ""), map[string]any{"recurrence": "monthly", "weekdays": []int{1}})
	want(t, got, http.StatusOK)
	if w := windowOf(t, got); *w.DayOfMonth != 13 || len(w.Weekdays) != 0 || w.Title != "Patch day" {
		t.Errorf("monthly %+v, want day 13 from the start and no weekdays", w)
	}
	got = e.do(http.MethodPatch, windowPath(w.ID, ""), map[string]any{"locations": []string{"master", " master ", ""}, "monitor_ids": []int64{}})
	want(t, got, http.StatusOK)
	if w := windowOf(t, got); fmt.Sprint(w.Locations) != "[master]" || len(w.MonitorIDs) != 0 {
		t.Errorf("targets %v %v, want only master", w.MonitorIDs, w.Locations)
	}
	want(t, e.do(http.MethodPatch, windowPath(w.ID, ""), map[string]any{}), http.StatusBadRequest)
	want(t, e.do(http.MethodPatch, windowPath(12345, ""), map[string]any{"title": "x"}), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, windowPath(12345, ""), nil), http.StatusNotFound)
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	m := e.monitor("api", "master")
	valid := func(changes map[string]any) map[string]any {
		body := map[string]any{"title": "Work", "starts_at": "2026-12-20T02:00", "duration_minutes": 60, "monitor_ids": []int64{m}}
		for k, v := range changes {
			if v == nil {
				delete(body, k)
			} else {
				body[k] = v
			}
		}
		return body
	}
	tests := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"no title", valid(map[string]any{"title": " "}), "title"},
		{"unknown recurrence", valid(map[string]any{"recurrence": "hourly"}), "recurrence"},
		{"no start", valid(map[string]any{"starts_at": nil}), "starts_at"},
		{"bad start", valid(map[string]any{"starts_at": "20 December"}), "starts_at"},
		{"end before start", valid(map[string]any{"ends_at": "2026-12-20T01:00"}), "ends_at"},
		{"once too long", valid(map[string]any{"ends_at": "2027-02-20T01:00"}), "ends_at"},
		{"daily too long", valid(map[string]any{"recurrence": "daily", "duration_minutes": 1441}), "duration_minutes"},
		{"no duration", valid(map[string]any{"duration_minutes": 0}), "duration_minutes"},
		{"no weekdays", valid(map[string]any{"recurrence": "weekly", "weekdays": []int{}}), "weekdays"},
		{"bad weekday", valid(map[string]any{"recurrence": "weekly", "weekdays": []int{7}}), "weekdays"},
		{"bad day of month", valid(map[string]any{"recurrence": "monthly", "day_of_month": 32}), "day_of_month"},
		{"bad time zone", valid(map[string]any{"time_zone": "Mars/Olympus"}), "time_zone"},
		{"covers nothing", valid(map[string]any{"monitor_ids": nil}), "monitor_ids"},
		{"unknown monitor", valid(map[string]any{"monitor_ids": []int64{m + 100}}), "monitor_ids"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPost, "/api/maintenance", tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if f, _ := got.body["fields"].(map[string]any); f[tt.field] == nil {
				t.Errorf("fields %v, want one for %s", f, tt.field)
			}
		})
	}
}
