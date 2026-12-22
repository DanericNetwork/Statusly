package statuspage

import (
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// TestPublicDownTime checks each day's down time on a public page: how
// long the monitor's status was down, from its status changes, split at
// UTC midnight and cut to the days shown.
func TestPublicDownTime(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	e.svc.now = func() time.Time { return now }
	today := now.Truncate(day)
	from := today.Add(-29 * day)

	api, db, quiet := e.monitor("api"), e.monitor("db"), e.monitor("quiet")
	change := func(id int64, fromStatus, toStatus string, at time.Time) {
		t.Helper()
		err := store.New(e.pool).InsertMonitorEvent(t.Context(), store.InsertMonitorEventParams{
			MonitorID: id, FromStatus: fromStatus, ToStatus: toStatus, At: at,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// An outage over before the days shown counts nowhere.
	change(api, "up", "down", from.Add(-10*day))
	change(api, "down", "up", from.Add(-9*day))
	// One that began before them counts from the first day on.
	change(api, "up", "down", from.Add(-2*time.Hour))
	change(api, "down", "up", from.Add(30*time.Minute))
	// One over midnight counts on both days; maintenance ends it.
	change(api, "up", "down", today.Add(-3*day+23*time.Hour))
	change(api, "down", "maintenance", today.Add(-2*day+90*time.Minute))
	change(api, "maintenance", "up", today.Add(-2*day+3*time.Hour))
	// One still going counts until now.
	change(api, "up", "down", today.Add(14*time.Hour))
	// Degraded and paused are not down, and end it.
	change(db, "pending", "up", from.Add(-20*day))
	change(db, "up", "down", from.Add(10*day+12*time.Hour))
	change(db, "down", "degraded", from.Add(10*day+12*time.Hour+20*time.Minute+30*time.Second))
	change(db, "degraded", "down", from.Add(11*day))
	change(db, "down", "paused", from.Add(11*day+time.Minute))

	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "history_days": 30, "published": true})
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(group("", mon(api), mon(db), mon(quiet)))), http.StatusOK)

	got := e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	var pub PublicPage
	decode(t, got.body["status_page"], &pub)

	for _, tc := range []struct {
		name string
		down map[int]time.Duration
	}{
		{"api", map[int]time.Duration{0: 30 * time.Minute, 26: time.Hour, 27: 90 * time.Minute, 29: time.Hour}},
		{"db", map[int]time.Duration{10: 20*time.Minute + 30*time.Second, 11: time.Minute}},
		{"quiet", nil},
	} {
		var m *PublicMonitor
		for i := range pub.Groups[0].Monitors {
			if pub.Groups[0].Monitors[i].Name == tc.name {
				m = &pub.Groups[0].Monitors[i]
			}
		}
		if m == nil {
			t.Fatalf("%s is not on the page", tc.name)
		}
		for i, d := range m.Days {
			if want := int64(tc.down[i] / time.Second); d.DownSeconds != want {
				t.Errorf("%s day %d (%s): down %ds, want %ds", tc.name, i, d.At.Format(time.DateOnly), d.DownSeconds, want)
			}
		}
	}
}
