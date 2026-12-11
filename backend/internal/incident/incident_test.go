package incident

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// env is the incident routes and the auth routes on a fresh database, with
// a signed-in browser and a clock that moves a second per reading, so the
// timeline's order doesn't hang on the machine's clock.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *httptest.Server
	client *http.Client
	csrf   string
}

// start is the fake clock's first reading.
var start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	s := New(e.pool, discard)
	var mu sync.Mutex
	clock := start
	s.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(time.Second)
		return clock
	}
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), s.Routes(a)} {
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

// do sends a JSON request with e's cookies and CSRF token.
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
	if e.csrf != "" {
		req.Header.Set(auth.CSRFHeader, e.csrf)
	}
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

// decode turns an answer's value into v.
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

func detailOf(t *testing.T, a answer) Detail {
	t.Helper()
	var d Detail
	decode(t, a.body["incident"], &d)
	return d
}

func fields(a answer) map[string]any {
	f, _ := a.body["fields"].(map[string]any)
	return f
}

func path(id int64, rest string) string {
	return "/api/incidents/" + strconv.FormatInt(id, 10) + rest
}

func updatePath(id, updateID int64) string {
	return path(id, "/updates/"+strconv.FormatInt(updateID, 10))
}

func (e *env) create(body map[string]any) Detail {
	e.t.Helper()
	got := e.do(http.MethodPost, "/api/incidents", body)
	want(e.t, got, http.StatusCreated)
	return detailOf(e.t, got)
}

// post posts an update and returns the incident after it.
func (e *env) post(id int64, status, message string) Detail {
	e.t.Helper()
	got := e.do(http.MethodPost, path(id, "/updates"), map[string]any{"status": status, "message": message})
	want(e.t, got, http.StatusCreated)
	return detailOf(e.t, got)
}

// monitor stores a monitor straight in the database and returns its id.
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

// statusPage stores a status page straight in the database and returns
// its id.
func (e *env) statusPage(slug string) int64 {
	e.t.Helper()
	row, err := store.New(e.pool).CreateStatusPage(e.t.Context(), store.CreateStatusPageParams{
		Slug: slug, Title: slug, Style: "bars", Theme: "auto", HistoryDays: 90, Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return row.ID
}

// statuses lists the statuses of a timeline, in its order.
func statuses(d Detail) []string {
	out := make([]string, len(d.Updates))
	for i, u := range d.Updates {
		out[i] = u.Status
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTimeline(t *testing.T) {
	e := newEnv(t)
	api := e.monitor("api")
	page := e.statusPage("acme")

	inc := e.create(map[string]any{
		"title": " API errors ", "impact": "major", "message": "We are looking into it.",
		"monitor_ids": []int64{api, api}, "status_page_ids": []int64{page},
	})
	if inc.Title != "API errors" || inc.Impact != "major" || inc.Status != "investigating" || inc.ResolvedAt != nil {
		t.Errorf("new incident: %+v", inc.Incident)
	}
	if len(inc.Monitors) != 1 || inc.Monitors[0].Name != "api" || len(inc.StatusPages) != 1 || inc.StatusPages[0].Slug != "acme" {
		t.Errorf("links: monitors %+v, pages %+v", inc.Monitors, inc.StatusPages)
	}
	if len(inc.Updates) != 1 || inc.Updates[0].Author == nil || inc.Updates[0].Author.Email != "ada@example.com" {
		t.Fatalf("first update: %+v", inc.Updates)
	}

	e.post(inc.ID, "identified", "A bad deploy.")
	e.post(inc.ID, "monitoring", "Rolled back.")
	resolved := e.post(inc.ID, "resolved", "All good.")

	got := e.do(http.MethodGet, path(inc.ID, ""), nil)
	want(t, got, http.StatusOK)
	d := detailOf(t, got)
	if s := statuses(d); !equal(s, []string{"investigating", "identified", "monitoring", "resolved"}) {
		t.Errorf("timeline %v, want every update in order", s)
	}
	for i := 1; i < len(d.Updates); i++ {
		if !d.Updates[i].CreatedAt.After(d.Updates[i-1].CreatedAt) {
			t.Errorf("update %d at %v, not after %v", i, d.Updates[i].CreatedAt, d.Updates[i-1].CreatedAt)
		}
	}
	if d.Status != "resolved" || d.ResolvedAt == nil || !d.ResolvedAt.Equal(d.Updates[3].CreatedAt) {
		t.Errorf("status %q, resolved_at %v: want resolved when the last update was posted", d.Status, d.ResolvedAt)
	}
	if resolved.Status != "resolved" {
		t.Errorf("the answer to the resolving update says %q", resolved.Status)
	}

	// A later update reopens it.
	reopened := e.post(inc.ID, "investigating", "It's back.")
	if reopened.Status != "investigating" || reopened.ResolvedAt != nil {
		t.Errorf("after a new update: status %q, resolved_at %v", reopened.Status, reopened.ResolvedAt)
	}
}

func TestList(t *testing.T) {
	e := newEnv(t)
	old := e.create(map[string]any{"title": "Old", "impact": "minor", "message": "m", "started_at": "2026-01-01T00:00:00Z"})
	e.post(old.ID, "resolved", "Fixed.")
	early := e.create(map[string]any{"title": "Early", "impact": "minor", "message": "m", "started_at": "2026-02-01T00:00:00Z"})
	late := e.create(map[string]any{"title": "Late", "impact": "none", "message": "m", "started_at": "2026-02-02T00:00:00Z"})
	e.post(early.ID, "resolved", "Fixed.")
	_ = late

	got := e.do(http.MethodGet, "/api/incidents", nil)
	want(t, got, http.StatusOK)
	var list []Incident
	decode(t, got.body["incidents"], &list)
	var titles []string
	for _, inc := range list {
		titles = append(titles, inc.Title)
	}
	// Open first, then the latest resolved.
	if !equal(titles, []string{"Late", "Early", "Old"}) {
		t.Errorf("list %v", titles)
	}
	if _, ok := got.body["incidents"].([]any)[0].(map[string]any)["updates"]; ok {
		t.Error("the list has the updates; only one incident's answer should")
	}
}

func TestUpdateIncident(t *testing.T) {
	e := newEnv(t)
	api, web := e.monitor("api"), e.monitor("web")
	page := e.statusPage("acme")
	inc := e.create(map[string]any{"title": "Slow", "impact": "minor", "message": "m", "monitor_ids": []int64{api}})

	got := e.do(http.MethodPatch, path(inc.ID, ""), map[string]any{
		"title": "Very slow", "impact": "critical", "started_at": "2026-02-28T10:00:00+01:00",
		"monitor_ids": []int64{web, api}, "status_page_ids": []int64{page},
	})
	want(t, got, http.StatusOK)
	d := detailOf(t, got)
	if d.Title != "Very slow" || d.Impact != "critical" || !d.StartedAt.Equal(time.Date(2026, 2, 28, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("after PATCH: %+v", d.Incident)
	}
	if len(d.Monitors) != 2 || d.Monitors[0].Name != "api" || d.Monitors[1].Name != "web" || len(d.StatusPages) != 1 {
		t.Errorf("links after PATCH: %+v, %+v", d.Monitors, d.StatusPages)
	}

	// Fields that aren't sent stay; an empty list removes the links.
	got = e.do(http.MethodPatch, path(inc.ID, ""), map[string]any{"monitor_ids": []int64{}})
	want(t, got, http.StatusOK)
	d = detailOf(t, got)
	if d.Title != "Very slow" || len(d.Monitors) != 0 || len(d.StatusPages) != 1 || len(d.Updates) != 1 {
		t.Errorf("after clearing the monitors: %+v", d)
	}

	want(t, e.do(http.MethodPatch, path(inc.ID, ""), map[string]any{}), http.StatusBadRequest)
	want(t, e.do(http.MethodDelete, path(inc.ID, ""), nil), http.StatusNoContent)
	want(t, e.do(http.MethodGet, path(inc.ID, ""), nil), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, path(inc.ID, ""), nil), http.StatusNotFound)
	want(t, e.do(http.MethodPatch, path(inc.ID, ""), map[string]any{"title": "Gone"}), http.StatusNotFound)
	want(t, e.do(http.MethodPost, path(inc.ID, "/updates"), map[string]any{"status": "resolved", "message": "m"}), http.StatusNotFound)
	want(t, e.do(http.MethodGet, "/api/incidents/nope", nil), http.StatusNotFound)
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	inc := e.create(map[string]any{"title": "Slow", "impact": "minor", "message": "m"})
	valid := func(change map[string]any) map[string]any {
		body := map[string]any{"title": "T", "impact": "minor", "message": "m"}
		for k, v := range change {
			if v == nil {
				delete(body, k)
			} else {
				body[k] = v
			}
		}
		return body
	}
	tests := []struct {
		name   string
		method string
		path   string
		body   map[string]any
		field  string
	}{
		{"no title", http.MethodPost, "/api/incidents", valid(map[string]any{"title": " "}), "title"},
		{"long title", http.MethodPost, "/api/incidents", valid(map[string]any{"title": string(bytes.Repeat([]byte("a"), MaxTitleLength+1))}), "title"},
		{"no impact", http.MethodPost, "/api/incidents", valid(map[string]any{"impact": nil}), "impact"},
		{"unknown impact", http.MethodPost, "/api/incidents", valid(map[string]any{"impact": "huge"}), "impact"},
		{"no message", http.MethodPost, "/api/incidents", valid(map[string]any{"message": nil}), "message"},
		{"unknown status", http.MethodPost, "/api/incidents", valid(map[string]any{"status": "fixed"}), "status"},
		{"bad start", http.MethodPost, "/api/incidents", valid(map[string]any{"started_at": "yesterday"}), "started_at"},
		{"future start", http.MethodPost, "/api/incidents", valid(map[string]any{"started_at": "2999-01-01T00:00:00Z"}), "started_at"},
		{"unknown monitor", http.MethodPost, "/api/incidents", valid(map[string]any{"monitor_ids": []int64{999}}), "monitor_ids"},
		{"unknown status page", http.MethodPost, "/api/incidents", valid(map[string]any{"status_page_ids": []int64{999}}), "status_page_ids"},
		{"status by PATCH", http.MethodPatch, path(inc.ID, ""), map[string]any{"status": "resolved"}, "status"},
		{"empty title by PATCH", http.MethodPatch, path(inc.ID, ""), map[string]any{"title": ""}, "title"},
		{"update without status", http.MethodPost, path(inc.ID, "/updates"), map[string]any{"message": "m"}, "status"},
		{"update without message", http.MethodPost, path(inc.ID, "/updates"), map[string]any{"status": "resolved", "message": "  "}, "message"},
		{"long message", http.MethodPost, path(inc.ID, "/updates"), map[string]any{"status": "resolved", "message": string(bytes.Repeat([]byte("a"), MaxMessageLength+1))}, "message"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(tt.method, tt.path, tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if _, ok := fields(got)[tt.field]; !ok {
				t.Errorf("fields %v, want %q", fields(got), tt.field)
			}
		})
	}
	// Nothing refused was stored.
	got := e.do(http.MethodGet, path(inc.ID, ""), nil)
	want(t, got, http.StatusOK)
	if d := detailOf(t, got); d.Title != "Slow" || d.Status != "investigating" || len(d.Updates) != 1 {
		t.Errorf("after refused changes: %+v", d)
	}
}

func TestEditAndDeleteUpdates(t *testing.T) {
	e := newEnv(t)
	inc := e.create(map[string]any{"title": "Down", "impact": "major", "message": "Looking."})
	first := inc.Updates[0].ID

	// The only update can't go.
	got := e.do(http.MethodDelete, updatePath(inc.ID, first), nil)
	want(t, got, http.StatusConflict)
	if got.body["code"] != "last_update" {
		t.Errorf("code %v, want last_update", got.body["code"])
	}

	d := e.post(inc.ID, "monitoring", "Fixed, watching.")
	second := d.Updates[1].ID

	// Changing the newest update's status moves the incident with it.
	got = e.do(http.MethodPatch, updatePath(inc.ID, second), map[string]any{"status": "resolved"})
	want(t, got, http.StatusOK)
	d = detailOf(t, got)
	if d.Status != "resolved" || d.ResolvedAt == nil || d.Updates[1].Message != "Fixed, watching." {
		t.Errorf("after resolving by edit: %+v", d)
	}
	if !d.Updates[1].UpdatedAt.After(d.Updates[1].CreatedAt) {
		t.Errorf("edited update: updated_at %v, created_at %v", d.Updates[1].UpdatedAt, d.Updates[1].CreatedAt)
	}

	// Editing an older update keeps the status of the newest.
	got = e.do(http.MethodPatch, updatePath(inc.ID, first), map[string]any{"message": "Looking **hard**."})
	want(t, got, http.StatusOK)
	if d = detailOf(t, got); d.Status != "resolved" || d.Updates[0].Message != "Looking **hard**." {
		t.Errorf("after editing the first update: %+v", d)
	}
	want(t, e.do(http.MethodPatch, updatePath(inc.ID, first), map[string]any{}), http.StatusBadRequest)

	// Deleting the newest update falls back to the one before.
	got = e.do(http.MethodDelete, updatePath(inc.ID, second), nil)
	want(t, got, http.StatusOK)
	if d = detailOf(t, got); d.Status != "investigating" || d.ResolvedAt != nil || len(d.Updates) != 1 {
		t.Errorf("after deleting the resolving update: %+v", d)
	}

	// An update is reached only through its own incident.
	other := e.create(map[string]any{"title": "Other", "impact": "minor", "message": "m"})
	want(t, e.do(http.MethodPatch, updatePath(other.ID, first), map[string]any{"message": "x"}), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, updatePath(other.ID, first), nil), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, updatePath(inc.ID, second), nil), http.StatusNotFound)
}

func TestDeletingAMonitorOrStatusPageKeepsTheIncident(t *testing.T) {
	e := newEnv(t)
	api, web := e.monitor("api"), e.monitor("web")
	one, two := e.statusPage("one"), e.statusPage("two")
	inc := e.create(map[string]any{
		"title": "Down", "impact": "major", "message": "m",
		"monitor_ids": []int64{api, web}, "status_page_ids": []int64{one, two},
	})

	q := store.New(e.pool)
	if n, err := q.DeleteMonitor(t.Context(), api); err != nil || n != 1 {
		t.Fatalf("delete monitor: %d, %v", n, err)
	}
	if n, err := q.DeleteStatusPage(t.Context(), one); err != nil || n != 1 {
		t.Fatalf("delete status page: %d, %v", n, err)
	}

	got := e.do(http.MethodGet, path(inc.ID, ""), nil)
	want(t, got, http.StatusOK)
	d := detailOf(t, got)
	if len(d.Monitors) != 1 || d.Monitors[0].ID != web || len(d.StatusPages) != 1 || d.StatusPages[0].ID != two {
		t.Errorf("links: monitors %+v, pages %+v; want only the ones left", d.Monitors, d.StatusPages)
	}
	if d.Title != "Down" || len(d.Updates) != 1 {
		t.Errorf("incident after deletes: %+v", d)
	}
}

func TestSignedOut(t *testing.T) {
	e := newEnv(t)
	inc := e.create(map[string]any{"title": "Down", "impact": "major", "message": "m"})
	want(t, e.do(http.MethodPost, "/api/auth/logout", nil), http.StatusOK)
	want(t, e.do(http.MethodGet, "/api/incidents", nil), http.StatusUnauthorized)
	want(t, e.do(http.MethodGet, path(inc.ID, ""), nil), http.StatusUnauthorized)
}
