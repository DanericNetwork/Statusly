package display

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// incident stores an open incident with an update, affecting monitors and
// published on a status page when published is set, and returns its id.
func (e *env) incident(title, impact string, published bool, monitors ...int64) int64 {
	e.t.Helper()
	ctx := e.t.Context()
	q := store.New(e.pool)
	row, err := q.CreateIncident(ctx, store.CreateIncidentParams{Title: title, Impact: impact, StartedAt: time.Now(), Now: time.Now()})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := q.CreateIncidentUpdate(ctx, store.CreateIncidentUpdateParams{IncidentID: row.ID, Status: "investigating", Message: "Looking into it", Now: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
	if err := q.AddIncidentMonitors(ctx, store.AddIncidentMonitorsParams{IncidentID: row.ID, MonitorIds: monitors}); err != nil {
		e.t.Fatal(err)
	}
	if published {
		var page int64
		err := e.pool.QueryRow(ctx, `INSERT INTO status_pages (slug, title, style, theme, show_uptime, show_response_times,
			history_days, published, noindex, created_at, updated_at)
			VALUES ('page-' || $1::bigint, 'Status', 'list', 'auto', true, true, 90, true, false, now(), now()) RETURNING id`, row.ID).Scan(&page)
		if err != nil {
			e.t.Fatal(err)
		}
		if err := q.AddIncidentStatusPages(ctx, store.AddIncidentStatusPagesParams{IncidentID: row.ID, StatusPageIds: []int64{page}}); err != nil {
			e.t.Fatal(err)
		}
	}
	return row.ID
}

// window stores a one-off maintenance window covering monitors.
func (e *env) window(title string, starts time.Time, minutes int32, monitors ...int64) {
	e.t.Helper()
	q := store.New(e.pool)
	row, err := q.CreateMaintenanceWindow(e.t.Context(), store.CreateMaintenanceWindowParams{
		Title: title, Recurrence: "once", StartsAt: starts.UTC(), DurationMinutes: minutes, Weekdays: []int32{},
		TimeZone: "UTC", Enabled: true, Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := q.AddMaintenanceMonitors(e.t.Context(), store.AddMaintenanceMonitorsParams{WindowID: row.ID, MonitorIds: monitors}); err != nil {
		e.t.Fatal(err)
	}
}

type screenNoticesJSON struct {
	Status    string `json:"status"`
	Incidents []struct {
		Title    string `json:"title"`
		Impact   string `json:"impact"`
		Monitors []int  `json:"monitors"`
		Update   *struct {
			Message string `json:"message"`
		} `json:"update"`
	} `json:"incidents"`
	Maintenance []struct {
		Title    string `json:"title"`
		Active   bool   `json:"active"`
		Monitors []int  `json:"monitors"`
	} `json:"maintenance"`
}

func readNotices(t *testing.T, a answer) screenNoticesJSON {
	t.Helper()
	want(t, a, http.StatusOK)
	var out screenNoticesJSON
	if err := json.Unmarshal(a.raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A screen shows the open incidents of its monitors, by their keys, and
// the maintenance that covers them. A public display shows only the
// incidents a status page publishes without a password.
func TestScreenNotices(t *testing.T) {
	e, admin := newEnv(t)
	api := e.monitor("API")
	db := e.monitor("DB")
	other := e.monitor("Other")
	admin.screenDisplay("lobby", "public", []int64{api, db}, nil)
	private := admin.screenDisplay("noc", "token", []int64{api, db}, nil)
	_, secret := admin.newToken(private, "NOC")

	// Nothing yet: empty lists, never null.
	if got := e.visit("/api/public/displays/lobby"); string(got.raw) == "" || got.body["incidents"] == nil || got.body["maintenance"] == nil {
		t.Fatalf("incidents or maintenance missing: %s", got.raw)
	}

	e.incident("Database slow", "major", true, db)
	e.incident("Internal only", "minor", false, api)
	e.incident("Elsewhere", "critical", true, other)
	protected := e.incident("Behind a password", "critical", true, db)
	if _, err := e.pool.Exec(t.Context(), `UPDATE status_pages SET password_protected = true WHERE slug = 'page-' || $1::bigint`, protected); err != nil {
		t.Fatal(err)
	}
	resolved := e.incident("Over", "critical", true, api)
	if _, err := e.pool.Exec(t.Context(), `UPDATE incidents SET resolved_at = now(), status = 'resolved' WHERE id = $1`, resolved); err != nil {
		t.Fatal(err)
	}
	e.window("Upgrade", time.Now().Add(-10*time.Minute), 60, api)
	e.window("Later", time.Now().Add(2*time.Hour), 30, db)
	e.window("Next week", time.Now().Add(72*time.Hour), 30, db)
	e.window("Not ours", time.Now().Add(-10*time.Minute), 60, other)

	pub := readNotices(t, e.visit("/api/public/displays/lobby"))
	if len(pub.Incidents) != 1 || pub.Incidents[0].Title != "Database slow" {
		t.Fatalf("public incidents = %+v, want the published one only", pub.Incidents)
	}
	if got := pub.Incidents[0].Monitors; len(got) != 1 || got[0] != 1 {
		t.Errorf("incident monitors = %v, want [1]", got)
	}
	if u := pub.Incidents[0].Update; u == nil || u.Message != "Looking into it" {
		t.Errorf("incident update = %+v", u)
	}
	// The monitors aren't checked yet; the incident sets the status.
	if pub.Status != "partial_outage" {
		t.Errorf("status = %s, want partial_outage from the major incident", pub.Status)
	}
	if len(pub.Maintenance) != 2 || pub.Maintenance[0].Title != "Upgrade" || !pub.Maintenance[0].Active ||
		pub.Maintenance[1].Title != "Later" || pub.Maintenance[1].Active {
		t.Errorf("maintenance = %+v, want Upgrade in effect, then Later", pub.Maintenance)
	}
	if got := pub.Maintenance[0].Monitors; len(got) != 1 || got[0] != 0 {
		t.Errorf("maintenance monitors = %v, want [0]", got)
	}

	tok := readNotices(t, e.visit("/api/display-token/"+secret))
	if len(tok.Incidents) != 3 {
		t.Errorf("token incidents = %+v, want the three open ones of its monitors", tok.Incidents)
	}
}

// A change of an incident or a window tells the streams of displays with
// monitors to read their notices again, and hello names the version.
func TestNoticesEvent(t *testing.T) {
	e, admin := newEnv(t)
	e.s.UseVersion("v1.2.3")
	api := e.monitor("API")
	admin.screenDisplay("lobby", "public", []int64{api}, nil)
	admin.screenDisplay("empty", "public", nil, nil)

	lobby := e.openStream("/api/public/displays/lobby/events")
	var hello helloEvent
	if err := json.Unmarshal([]byte(lobby.hello), &hello); err != nil || hello.Version != "v1.2.3" || hello.UpdatedAt.IsZero() {
		t.Errorf("hello = %s, want updated_at and the version", lobby.hello)
	}
	res, err := http.Get(e.srv.URL + "/api/public/displays/lobby")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if v := res.Header.Get(versionHeader); v != "v1.2.3" {
		t.Errorf("version header = %q", v)
	}
	empty := e.openStream("/api/public/displays/empty/events")

	e.notify("incidents_changed", "")
	if name, data := lobby.next(); name != "notices" || data != "{}" {
		t.Errorf("event %s %s, want notices", name, data)
	}
	e.notify("maintenance_changed", "")
	if name, _ := lobby.next(); name != "notices" {
		t.Errorf("event %s, want notices", name)
	}
	empty.quiet()
}
