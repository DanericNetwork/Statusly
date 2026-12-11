package statuspage

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// incident stores an incident with its timeline: "investigating" at
// started, "identified" an hour later while open, "resolved" at resolved
// when set. It affects monitors and shows on pages.
func (e *env) incident(title, impact string, started time.Time, resolved *time.Time, monitors, pages []int64) {
	e.t.Helper()
	ctx := e.t.Context()
	q := store.New(e.pool)
	row, err := q.CreateIncident(ctx, store.CreateIncidentParams{Title: title, Impact: impact, StartedAt: started, Now: started})
	if err != nil {
		e.t.Fatal(err)
	}
	post := func(status, message string, at time.Time) {
		if err := q.CreateIncidentUpdate(ctx, store.CreateIncidentUpdateParams{
			IncidentID: row.ID, Status: status, Message: message, Now: at,
		}); err != nil {
			e.t.Fatal(err)
		}
	}
	post("investigating", "We are looking into it.", started)
	if resolved == nil {
		post("identified", "The **cause** is known.", started.Add(time.Hour))
	} else {
		post("resolved", "Fixed.", *resolved)
	}
	if err := q.AddIncidentMonitors(ctx, store.AddIncidentMonitorsParams{IncidentID: row.ID, MonitorIds: monitors}); err != nil {
		e.t.Fatal(err)
	}
	if err := q.AddIncidentStatusPages(ctx, store.AddIncidentStatusPagesParams{IncidentID: row.ID, StatusPageIds: pages}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := q.SyncIncidentStatus(ctx, store.SyncIncidentStatusParams{ID: row.ID, Now: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
}

// window stores a one-off maintenance window in UTC covering monitors and
// locations.
func (e *env) window(title string, start time.Time, minutes int32, enabled bool, monitors []int64, locations ...string) {
	e.t.Helper()
	ctx := e.t.Context()
	q := store.New(e.pool)
	row, err := q.CreateMaintenanceWindow(ctx, store.CreateMaintenanceWindowParams{
		Title: title, Description: "Planned work on " + title + ".", Recurrence: "once",
		StartsAt: start.UTC().Truncate(time.Minute), DurationMinutes: minutes, Weekdays: []int32{},
		TimeZone: "UTC", Enabled: enabled, Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if len(monitors) > 0 {
		if err := q.AddMaintenanceMonitors(ctx, store.AddMaintenanceMonitorsParams{WindowID: row.ID, MonitorIds: monitors}); err != nil {
			e.t.Fatal(err)
		}
	}
	if len(locations) > 0 {
		if err := q.AddMaintenanceLocations(ctx, store.AddMaintenanceLocationsParams{WindowID: row.ID, Locations: locations}); err != nil {
			e.t.Fatal(err)
		}
	}
}

// runsFrom gives a monitor a location it is checked from.
func (e *env) runsFrom(id int64, location string) {
	e.t.Helper()
	if err := store.New(e.pool).CreateMonitorLocation(e.t.Context(), store.CreateMonitorLocationParams{
		MonitorID: id, Location: location, NextRunAt: time.Now(),
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestPublicNotices(t *testing.T) {
	e := newEnv(t)
	api := e.secretMonitor("api-prod-eu-1", "up")
	db := e.secretMonitor("postgres-primary", "up")
	web := e.secretMonitor("www", "up")
	other := e.secretMonitor("billing-internal", "up")
	for _, id := range []int64{api, db, web} {
		e.runsFrom(id, "agent-ams")
	}

	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "history_days": 30, "published": true})
	q := e.create(map[string]any{"slug": "other", "title": "Other"})
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(
		group("Core", mon(api, "API"), mon(db, "Database")),
		group("", mon(web, "Web")),
	)), http.StatusOK)

	now := time.Now().UTC()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	resolvedAt := ago(2 * day)
	e.incident("Login fails", "major", ago(2*time.Hour), nil, []int64{api, other}, []int64{p.ID})
	e.incident("Billing slow", "minor", ago(time.Hour), nil, []int64{api}, []int64{q.ID})
	e.incident("Database down", "critical", ago(3*day), &resolvedAt, []int64{db}, []int64{p.ID})
	old := ago(100 * day)
	e.incident("Long ago", "major", old.Add(-time.Hour), &old, []int64{db}, []int64{p.ID})

	e.window("Database upgrade", ago(30*time.Minute), 120, true, []int64{db})
	e.window("Agent move", now.Add(3*day), 60, true, nil, "agent-ams")
	e.window("Far ahead", now.Add(10*day), 60, true, []int64{db})
	e.window("Switched off", ago(10*time.Minute), 60, false, []int64{api})
	e.window("Billing only", ago(10*time.Minute), 60, true, []int64{other})
	e.window("Done", ago(2*time.Hour), 60, true, []int64{api})

	got := e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)

	// The shape, exactly.
	page := got.body["status_page"].(map[string]any)
	incidents, _ := page["incidents"].([]any)
	maintenance, _ := page["maintenance"].([]any)
	if len(incidents) != 1 || len(maintenance) != 2 {
		t.Fatalf("%d incidents and %d maintenance notices, want 1 and 2: %s", len(incidents), len(maintenance), got.raw)
	}
	wantKeys(t, "an incident", incidents[0], "title", "impact", "status", "started_at", "resolved_at", "monitors", "updates")
	for _, u := range incidents[0].(map[string]any)["updates"].([]any) {
		wantKeys(t, "an update", u, "status", "message", "created_at")
	}
	wantKeys(t, "a maintenance notice", maintenance[0], "title", "description", "starts_at", "ends_at", "active", "monitors")
	// Nothing about monitors off the page, nor who wrote an update.
	for _, secret := range []string{"billing-internal", "Billing", "ada@example.com", "author", "agent-ams", "api-prod-eu-1", "postgres-primary"} {
		if strings.Contains(string(got.raw), secret) {
			t.Errorf("the public answer contains %q: %s", secret, got.raw)
		}
	}

	var pub PublicPage
	decode(t, page, &pub)
	// Every monitor is up or in maintenance, but the open major incident
	// makes it a partial outage.
	if pub.Status != OverallPartialOutage {
		t.Errorf("status %q, want partial_outage", pub.Status)
	}
	inc := pub.Incidents[0]
	if inc.Title != "Login fails" || inc.Impact != "major" || inc.Status != "identified" || inc.ResolvedAt != nil ||
		!slices.Equal(inc.Monitors, []string{"API"}) {
		t.Errorf("incident %+v", inc)
	}
	if len(inc.Updates) != 2 || inc.Updates[0].Status != "identified" || inc.Updates[0].Message != "The **cause** is known." ||
		inc.Updates[1].Status != "investigating" {
		t.Errorf("updates %+v, want newest first", inc.Updates)
	}

	type notice struct {
		title    string
		active   bool
		monitors string
	}
	var notices []notice
	for _, m := range pub.Maintenance {
		notices = append(notices, notice{m.Title, m.Active, strings.Join(m.Monitors, ",")})
	}
	if want := []notice{{"Database upgrade", true, "Database"}, {"Agent move", false, "API,Database,Web"}}; !slices.Equal(notices, want) {
		t.Errorf("maintenance %+v, want %+v", notices, want)
	}
	if m := pub.Maintenance[1]; !m.StartsAt.Equal(now.Add(3*day).Truncate(time.Minute)) || m.EndsAt.Sub(m.StartsAt) != time.Hour {
		t.Errorf("upcoming %v to %v", m.StartsAt, m.EndsAt)
	}

	mons := map[string]PublicMonitor{}
	for _, g := range pub.Groups {
		for _, m := range g.Monitors {
			mons[m.Name] = m
		}
	}
	// The window in effect shows on its monitor before it is applied.
	if s := mons["Database"].Status; s != "maintenance" {
		t.Errorf("Database status %q, want maintenance", s)
	}
	if i := mons["API"].IncidentImpact; i == nil || *i != "major" {
		t.Errorf("API incident_impact %v, want major", i)
	}
	if i := mons["Database"].IncidentImpact; i != nil {
		t.Errorf("Database incident_impact %q, want null: its incident is resolved", *i)
	}
	dayTitles := func(m PublicMonitor) map[string][]string {
		out := map[string][]string{}
		for _, d := range m.Days {
			for _, i := range d.Incidents {
				out[d.At.Format(time.DateOnly)] = append(out[d.At.Format(time.DateOnly)], i.Title+"/"+i.Impact)
			}
		}
		return out
	}
	date := func(t time.Time) string { return t.Truncate(day).Format(time.DateOnly) }
	wantDays := map[string][]string{}
	for d := ago(3 * day).Truncate(day); !d.After(resolvedAt); d = d.Add(day) {
		wantDays[date(d)] = []string{"Database down/critical"}
	}
	if got := dayTitles(mons["Database"]); fmt.Sprint(got) != fmt.Sprint(wantDays) {
		t.Errorf("Database days %v, want %v", got, wantDays)
	}
	apiDays := dayTitles(mons["API"])
	for d := ago(2 * time.Hour).Truncate(day); !d.After(now); d = d.Add(day) {
		if !slices.Equal(apiDays[date(d)], []string{"Login fails/major"}) {
			t.Errorf("API on %s: %v, want Login fails", date(d), apiDays[date(d)])
		}
	}

	// The history: what ended in the last 90 days, the latest first.
	got = e.visit(http.MethodGet, "/api/public/status/acme/history")
	want(t, got, http.StatusOK)
	if cc := got.header.Get("Cache-Control"); cc != "public, max-age=30" {
		t.Errorf("history Cache-Control %q", cc)
	}
	wantKeys(t, "the history answer", got.body, "history")
	history := got.body["history"].(map[string]any)
	wantKeys(t, "the history", history, "items", "page", "pages")
	items := history["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("%d history items, want 2: %s", len(items), got.raw)
	}
	wantKeys(t, "a maintenance item", items[0], "maintenance")
	wantKeys(t, "an incident item", items[1], "incident")
	wantKeys(t, "a past incident", items[1].(map[string]any)["incident"], "title", "impact", "status", "started_at", "resolved_at", "monitors", "updates")
	var h PublicHistory
	decode(t, history, &h)
	if h.Page != 1 || h.Pages != 1 {
		t.Errorf("page %d of %d, want 1 of 1", h.Page, h.Pages)
	}
	if m := h.Items[0].Maintenance; m == nil || m.Title != "Done" || m.Active || !slices.Equal(m.Monitors, []string{"API"}) {
		t.Errorf("first item %+v, want the finished window", h.Items[0])
	}
	if i := h.Items[1].Incident; i == nil || i.Title != "Database down" || i.Status != "resolved" || len(i.Updates) != 2 || i.Updates[0].Status != "resolved" {
		t.Errorf("second item %+v, want the resolved incident with its timeline", h.Items[1])
	}

	// 20 per page.
	for i := range 20 {
		at := ago(time.Duration(i+10) * day)
		e.incident(fmt.Sprintf("Blip %d", i), "minor", at.Add(-time.Hour), &at, nil, []int64{p.ID})
	}
	got = e.visit(http.MethodGet, "/api/public/status/acme/history?page=2")
	want(t, got, http.StatusOK)
	decode(t, got.body["history"], &h)
	if h.Page != 2 || h.Pages != 2 || len(h.Items) != 2 || h.Items[1].Incident == nil || h.Items[1].Incident.Title != "Blip 19" {
		t.Errorf("page 2: %+v", h)
	}
	got = e.visit(http.MethodGet, "/api/public/status/acme/history?page=3")
	want(t, got, http.StatusOK)
	decode(t, got.body["history"], &h)
	if len(h.Items) != 0 || h.Pages != 2 {
		t.Errorf("past the last page: %+v", h)
	}
	for _, bad := range []string{"0", "-1", "two", "99999999999999999999"} {
		want(t, e.visit(http.MethodGet, "/api/public/status/acme/history?page="+bad), http.StatusBadRequest)
	}
	want(t, e.visit(http.MethodGet, "/api/public/status/other/history"), http.StatusNotFound)
}
