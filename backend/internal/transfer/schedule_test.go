package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(t *testing.T, loc *time.Location, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDue(t *testing.T) {
	ams := mustLoad(t, "Europe/Amsterdam")
	p := func(s string) *time.Time { v := at(t, ams, s); return &v }
	tests := []struct {
		name                string
		schedule, clock     string
		now                 string
		lastStart, lastGood *time.Time
		want                bool
	}{
		{"off never runs", ScheduleOff, "04:00", "2026-12-12 05:00", nil, nil, false},
		{"daily, never ran", ScheduleDaily, "04:00", "2026-12-12 05:00", nil, nil, true},
		{"daily, before the time, ran yesterday", ScheduleDaily, "04:00", "2026-12-12 03:59", p("2026-12-11 04:00"), p("2026-12-11 04:00"), false},
		{"daily, at the time", ScheduleDaily, "04:00", "2026-12-12 04:00", p("2026-12-11 04:00"), p("2026-12-11 04:00"), true},
		{"daily, ran this slot", ScheduleDaily, "04:00", "2026-12-12 09:00", p("2026-12-12 04:00"), p("2026-12-12 04:00"), false},
		{"daily, failed this slot", ScheduleDaily, "04:00", "2026-12-12 09:00", p("2026-12-12 04:00"), p("2026-12-11 04:00"), false},
		{"daily, failed yesterday", ScheduleDaily, "04:00", "2026-12-12 04:01", p("2026-12-11 04:00"), p("2026-12-10 04:00"), true},
		{"weekly, never ran", ScheduleWeekly, "04:00", "2026-12-12 05:00", nil, nil, true},
		{"weekly, ran six days ago", ScheduleWeekly, "04:00", "2026-12-12 05:00", p("2026-12-06 04:00"), p("2026-12-06 04:00"), false},
		{"weekly, ran seven days ago", ScheduleWeekly, "04:00", "2026-12-12 04:00", p("2026-12-05 04:00"), p("2026-12-05 04:00"), true},
		{"weekly, ran late seven days ago", ScheduleWeekly, "04:00", "2026-12-12 04:00", p("2026-12-05 11:00"), p("2026-12-05 11:00"), true},
		{"weekly, failed this slot", ScheduleWeekly, "04:00", "2026-12-12 09:00", p("2026-12-12 04:00"), p("2026-12-05 04:00"), false},
		{"weekly, failed yesterday", ScheduleWeekly, "04:00", "2026-12-13 04:00", p("2026-12-12 04:00"), p("2026-12-05 04:00"), true},
		// The clocks go back an hour on 25 October 2026: still 04:00 local.
		{"daily, across daylight saving time", ScheduleDaily, "04:00", "2026-10-25 03:30", p("2026-10-24 04:00"), p("2026-10-24 04:00"), false},
		{"weekly, across daylight saving time", ScheduleWeekly, "04:00", "2026-10-25 04:00", p("2026-10-18 04:00"), p("2026-10-18 04:00"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := due(tt.schedule, tt.clock, ams, at(t, ams, tt.now), tt.lastStart, tt.lastGood); got != tt.want {
				t.Errorf("due = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNextRun(t *testing.T) {
	ams := mustLoad(t, "Europe/Amsterdam")
	p := func(s string) *time.Time { v := at(t, ams, s); return &v }
	now := at(t, ams, "2026-12-12 09:00")
	if got := nextRun(ScheduleOff, "04:00", ams, now, nil, nil); got != nil {
		t.Errorf("off: %v, want nil", got)
	}
	if got := nextRun(ScheduleDaily, "04:00", ams, now, nil, nil); got == nil || !got.Equal(now) {
		t.Errorf("daily, due: %v, want now", got)
	}
	if got := nextRun(ScheduleDaily, "04:00", ams, now, p("2026-12-12 04:00"), p("2026-12-12 04:00")); got == nil || !got.Equal(at(t, ams, "2026-12-13 04:00")) {
		t.Errorf("daily: %v, want tomorrow 04:00", got)
	}
	if got := nextRun(ScheduleWeekly, "04:00", ams, now, p("2026-12-10 04:00"), p("2026-12-10 04:00")); got == nil || !got.Equal(at(t, ams, "2026-12-17 04:00")) {
		t.Errorf("weekly: %v, want 17 December 04:00", got)
	}
}

// scheduleEnv is a seeded instance with scheduled exports into a
// temporary directory, and a clock the test moves.
type scheduleEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	box  *crypt.Box
	cfg  *settings.Store
	svc  *Service
	dir  string
	now  time.Time
}

func newScheduleEnv(t *testing.T, env map[string]string) *scheduleEnv {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	seed(t, pool, box)
	getenv := func(k string) string { return env[k] }
	cfg, err := settings.Open(t.Context(), pool, box, getenv, discard)
	if err != nil {
		t.Fatal(err)
	}
	e := &scheduleEnv{t: t, pool: pool, box: box, cfg: cfg, dir: t.TempDir(), now: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	e.svc = New(pool, source(box, env), func() string { return "https://status.example.com" }, discard).
		UseSchedule(Schedule{Settings: cfg, Dir: e.dir})
	e.svc.now = func() time.Time { return e.now }
	return e
}

func (e *scheduleEnv) set(key string, value any) {
	e.t.Helper()
	raw, _ := json.Marshal(value)
	if err := e.cfg.Set(e.t.Context(), key, raw); err != nil {
		e.t.Fatalf("set %s: %v", key, err)
	}
}

func (e *scheduleEnv) files() []string {
	e.t.Helper()
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		out = append(out, en.Name())
	}
	return out
}

func TestRunScheduleDaily(t *testing.T) {
	e := newScheduleEnv(t, nil)
	ctx := t.Context()

	// Off: nothing happens.
	if err := e.svc.RunSchedule(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.files(); len(got) != 0 {
		t.Fatalf("schedule off wrote %v", got)
	}

	e.set("export_passphrase", testPassphrase)
	e.set("export_time", "04:00") // time_zone is UTC in the seed
	e.set("export_keep", 2)
	e.set("export_schedule", ScheduleDaily)

	// One file per day: due at 09:00 (04:00 has passed), then not again
	// that day, then at 04:00 every next day. The oldest go past keep.
	var want []string
	for day, now := range []time.Time{
		e.now,
		time.Date(2026, 12, 13, 4, 0, 30, 0, time.UTC),
		time.Date(2026, 12, 14, 4, 0, 30, 0, time.UTC),
	} {
		e.now = now
		for range 3 { // more ticks in the same slot write nothing more
			if err := e.svc.RunSchedule(ctx); err != nil {
				t.Fatalf("day %d: %v", day, err)
			}
			e.now = e.now.Add(time.Minute)
		}
		want = append(want, scheduledFileName(now))
		if len(want) > 2 {
			want = want[1:]
		}
		if got := e.files(); !slices.Equal(got, want) {
			t.Fatalf("day %d: files %v, want %v", day, got, want)
		}
	}
	if n := count(t, e.pool, "scheduled_exports"); n != 3 {
		t.Errorf("scheduled_exports has %d rows, want 3", n)
	}

	// A scheduled file imports cleanly on a fresh instance.
	file, err := os.ReadFile(filepath.Join(e.dir, want[len(want)-1]))
	if err != nil {
		t.Fatal(err)
	}
	fresh := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, fresh, box)
	if err := restore(t, fresh, box, file, RestoreOptions{}); err != nil {
		t.Fatalf("restore the scheduled export: %v", err)
	}
	if got := count(t, fresh, "monitors"); got != 2 {
		t.Errorf("restored %d monitors, want 2", got)
	}
	if got := count(t, fresh, "check_results"); got != 5 {
		t.Errorf("restored %d check results, want 5 (history is in by default)", got)
	}
}

func TestRunScheduleFailure(t *testing.T) {
	// From the environment, so it is on without a passphrase.
	e := newScheduleEnv(t, map[string]string{"EXPORT_SCHEDULE": "daily"})
	exec(t, e.pool, `UPDATE notification_channels SET is_default = true`)
	exec(t, e.pool, `INSERT INTO notification_channels (name, type, config, created_at, updated_at, enabled, is_default)
		VALUES ('Off', 'discord', '{}', now(), now(), false, true), ('Other', 'discord', '{}', now(), now(), true, false)`)

	err := e.svc.RunSchedule(t.Context())
	if err == nil || !strings.Contains(err.Error(), "export_passphrase is not set") {
		t.Fatalf("RunSchedule = %v, want the missing passphrase", err)
	}
	var msg string
	if err := e.pool.QueryRow(t.Context(), `SELECT error FROM scheduled_exports`).Scan(&msg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "export_passphrase") {
		t.Errorf("recorded error %q", msg)
	}
	// One alert, to the enabled default channel only.
	var channel, event, reason string
	if err := e.pool.QueryRow(t.Context(), `SELECT c.name, n.event, n.payload->>'reason'
		FROM notifications n JOIN notification_channels c ON c.id = n.channel_id`).Scan(&channel, &event, &reason); err != nil {
		t.Fatalf("one notification: %v", err)
	}
	if channel != "Ops" || event != "export_failed" || reason != msg {
		t.Errorf("notification to %s: %s, %q", channel, event, reason)
	}
	if got := e.files(); len(got) != 0 {
		t.Errorf("a failed export left %v", got)
	}

	// Not tried again in the same slot.
	if err := e.svc.RunSchedule(t.Context()); err != nil {
		t.Fatalf("second tick: %v", err)
	}
	if n := count(t, e.pool, "notifications"); n != 1 {
		t.Errorf("%d notifications after the second tick, want 1", n)
	}
}

func TestRunScheduleCutOffRunsAgain(t *testing.T) {
	e := newScheduleEnv(t, nil)
	e.set("export_passphrase", testPassphrase)
	e.set("export_schedule", ScheduleDaily)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.svc.RunSchedule(ctx); err == nil {
		t.Fatal("RunSchedule with a canceled context succeeded")
	}
	if n := count(t, e.pool, "scheduled_exports"); n != 0 {
		t.Errorf("a cut-off run left %d rows, want 0", n)
	}
	if got := e.files(); len(got) != 0 {
		t.Errorf("a cut-off run left %v", got)
	}
	if err := e.svc.RunSchedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.files(); len(got) != 1 {
		t.Errorf("files after the restart: %v", got)
	}
}

func TestScheduleRoutes(t *testing.T) {
	e := newScheduleEnv(t, nil)
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), e.svc.AdminRoutes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h := &handlerEnv{t: t, srv: srv}
	admin := h.signIn("boss@example.com")
	member := h.signIn("member@example.com")
	exec(t, e.pool, `UPDATE users SET role = 'admin' WHERE email = 'boss@example.com'`)

	if res := member.json(http.MethodGet, "/api/admin/transfer/scheduled", ""); res["code"] != "admin_only" {
		t.Errorf("member: %v", res)
	}

	res := admin.json(http.MethodGet, "/api/admin/transfer/scheduled", "")
	if res["available"] != true || res["last_run"] != nil || res["next_run"] != nil {
		t.Errorf("first view: %v", res)
	}
	if s, _ := res["settings"].([]any); len(s) != len(scheduleSettings) {
		t.Errorf("settings: %v", res["settings"])
	}

	// On without a passphrase: refused, and nothing saved.
	res = admin.json(http.MethodPut, "/api/admin/transfer/scheduled", `{"settings":{"export_schedule":"daily","export_keep":3}}`)
	if f, _ := res["fields"].(map[string]any); f["export_passphrase"] == nil {
		t.Fatalf("on without a passphrase: %v", res)
	}
	if got := settings.Get(e.cfg, settings.ExportKeep); got != 7 {
		t.Errorf("export_keep saved as %d by a refused save", got)
	}
	// A short passphrase is the setting's own error.
	res = admin.json(http.MethodPut, "/api/admin/transfer/scheduled", `{"settings":{"export_schedule":"daily","export_passphrase":"short"}}`)
	if f, _ := res["fields"].(map[string]any); f["export_passphrase"] == nil || settings.Get(e.cfg, settings.ExportSchedule) != ScheduleOff {
		t.Fatalf("short passphrase: %v", res)
	}
	// Other settings aren't taken here.
	res = admin.json(http.MethodPut, "/api/admin/transfer/scheduled", `{"settings":{"site_name":"x"}}`)
	if f, _ := res["fields"].(map[string]any); f["site_name"] == nil {
		t.Fatalf("site_name: %v", res)
	}

	res = admin.json(http.MethodPut, "/api/admin/transfer/scheduled",
		`{"settings":{"export_schedule":"daily","export_passphrase":"`+testPassphrase+`","export_keep":3}}`)
	if res["next_run"] == nil {
		t.Fatalf("on: %v", res)
	}
	if settings.Get(e.cfg, settings.ExportPassphrase) != testPassphrase || settings.Get(e.cfg, settings.ExportKeep) != 3 {
		t.Error("settings not saved")
	}
	// The passphrase never comes back.
	b, _ := json.Marshal(res)
	if bytes.Contains(b, []byte(testPassphrase)) {
		t.Error("the passphrase came back")
	}

	if err := e.svc.RunSchedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	res = admin.json(http.MethodGet, "/api/admin/transfer/scheduled", "")
	files, _ := res["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("files: %v", res)
	}
	name, _ := files[0].(map[string]any)["name"].(string)
	if last, _ := res["last_run"].(map[string]any); last["file"] != name || last["error"] != nil {
		t.Errorf("last_run: %v", res["last_run"])
	}

	get := func(c *handlerEnv, path string) (int, []byte, http.Header) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		r, err := c.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		return r.StatusCode, body, r.Header
	}
	status, body, header := get(admin, "/api/admin/transfer/scheduled/"+name)
	want, _ := os.ReadFile(filepath.Join(e.dir, name))
	if status != http.StatusOK || !bytes.Equal(body, want) || !strings.Contains(header.Get("Content-Disposition"), name) {
		t.Errorf("download: %d, %d bytes, %q", status, len(body), header.Get("Content-Disposition"))
	}
	if status, _, _ := get(member, "/api/admin/transfer/scheduled/"+name); status != http.StatusForbidden {
		t.Errorf("member download: %d", status)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"secret.txt", "..%2Fsecret.txt", "statusly-20261212T000000Z.statusly"} {
		if status, _, _ := get(admin, "/api/admin/transfer/scheduled/"+bad); status != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", bad, status)
		}
	}
}
