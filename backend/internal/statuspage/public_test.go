package statuspage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// visit sends a request without a session or CSRF token, as a visitor.
func (e *env) visit(method, path string) answer {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, http.NoBody)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	a := answer{status: res.StatusCode, header: res.Header}
	a.raw, _ = io.ReadAll(res.Body)
	_ = json.Unmarshal(a.raw, &a.body)
	return a
}

// secretMonitor stores a monitor with a URL, tags and a failing result,
// none of which a status page may show, and returns its id.
func (e *env) secretMonitor(name, status string) int64 {
	e.t.Helper()
	q := store.New(e.pool)
	row, err := q.CreateMonitor(e.t.Context(), store.CreateMonitorParams{
		Name: name, Type: "http", Config: []byte(`{"url": "https://intranet.acme.internal:8443/health"}`),
		IntervalSeconds: 60, TimeoutSeconds: 10, Tags: []string{"secret-tag"}, Confirmation: "quorum", Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if status == "paused" {
		_, err = q.PauseMonitor(e.t.Context(), store.PauseMonitorParams{Now: time.Now(), ID: row.ID})
	} else {
		err = q.SetMonitorStatus(e.t.Context(), store.SetMonitorStatusParams{Status: status, Now: time.Now(), ID: row.ID})
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return row.ID
}

// result records one check result of a monitor.
func (e *env) result(id int64, at time.Time, status string, latencyMs int32) {
	e.t.Helper()
	err := store.New(e.pool).InsertCheckResult(e.t.Context(), store.InsertCheckResultParams{
		MonitorID: id, CheckedAt: at, Status: status, LatencyMs: &latencyMs,
		Message: "dial tcp 10.1.2.3:8443: connection refused", Source: "master", MonitorDown: status == "down",
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// keys returns the keys of a JSON object, sorted.
func keys(t *testing.T, v any) []string {
	t.Helper()
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	out := make([]string, 0, len(obj))
	for k := range obj {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func wantKeys(t *testing.T, what string, v any, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := keys(t, v); !slices.Equal(got, want) {
		t.Errorf("%s has keys %v, want exactly %v", what, got, want)
	}
}

func TestPublicPage(t *testing.T) {
	e := newEnv(t)
	api := e.secretMonitor("api-prod-eu-1", "up")
	db := e.secretMonitor("postgres-primary", "down")
	paused := e.secretMonitor("legacy", "paused")

	now := time.Now().UTC()
	twoDaysAgo := now.Truncate(day).Add(-2*day + time.Hour)
	e.result(api, twoDaysAgo, "up", 100)
	e.result(api, twoDaysAgo.Add(time.Minute), "up", 300)
	e.result(api, now.Add(-time.Minute), "down", 0)
	e.result(db, now.Add(-time.Minute), "down", 50)
	// A day older than the page's history doesn't count.
	e.result(db, now.Add(-40*day), "up", 10)
	since := now.Add(-50 * day).Truncate(day)
	if _, err := store.New(e.pool).BuildCheckRollups(t.Context(), store.BuildCheckRollupsParams{Period: "day", Since: since}); err != nil {
		t.Fatal(err)
	}

	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "history_days": 30, "header_html": "<p>Hey</p>", "footer_html": "<p>Hi</p>"})
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(
		group("Empty"),
		group("Core", mon(api, "API"), mon(db)),
		group("", mon(paused, "Old")),
	)), http.StatusOK)
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/logo"), pngImage(t)), http.StatusOK)

	// A draft is not public: it answers as a slug no page has.
	for _, path := range []string{"/api/public/status/acme", "/api/public/status/acme/logo", "/api/public/status/nope"} {
		got := e.visit(http.MethodGet, path)
		want(t, got, http.StatusNotFound)
		if cc := got.header.Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", path, cc)
		}
	}
	want(t, e.visit(http.MethodHead, "/api/public/status/acme"), http.StatusNotFound)

	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"published": true}), http.StatusOK)

	head := e.visit(http.MethodHead, "/api/public/status/acme")
	want(t, head, http.StatusOK)
	if len(head.raw) != 0 {
		t.Errorf("HEAD answered a body: %s", head.raw)
	}

	got := e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	if cc := got.header.Get("Cache-Control"); cc != "public, max-age=30" {
		t.Errorf("Cache-Control %q, want public, max-age=30", cc)
	}

	// The shape, exactly: nothing else may come along.
	page := got.body["status_page"]
	wantKeys(t, "the answer", got.body, "status_page")
	wantKeys(t, "the page", page,
		"title", "description", "header_html", "footer_html", "style", "theme", "accent_color", "show_uptime", "show_response_times",
		"history_days", "noindex", "logo_url", "favicon_url", "custom_css_url", "status", "incidents", "maintenance", "groups")
	groups, _ := page.(map[string]any)["groups"].([]any)
	if len(groups) == 0 {
		t.Fatalf("no groups: %s", got.raw)
	}
	for _, g := range groups {
		wantKeys(t, "a group", g, "name", "monitors")
		for _, m := range g.(map[string]any)["monitors"].([]any) {
			wantKeys(t, "a monitor", m, "name", "url", "status", "incident_impact", "uptime", "latency_ms", "days")
			for _, d := range m.(map[string]any)["days"].([]any) {
				wantKeys(t, "a day", d, "at", "checks", "up", "down_seconds", "latency_ms", "incidents")
			}
		}
	}
	// Nothing about how the monitors are checked, or why they failed.
	for _, secret := range []string{"intranet", "acme.internal", "8443", "10.1.2.3", "connection refused", "secret-tag", "api-prod-eu-1", "legacy", "http"} {
		if strings.Contains(string(got.raw), secret) {
			t.Errorf("the public answer contains %q: %s", secret, got.raw)
		}
	}

	var pub PublicPage
	decode(t, page, &pub)
	if pub.Title != "Acme" || pub.HeaderHTML != "<p>Hey</p>" || pub.FooterHTML != "<p>Hi</p>" || pub.HistoryDays != 30 || pub.FaviconURL != nil {
		t.Errorf("page = %+v", pub)
	}
	if pub.LogoURL == nil || !strings.HasPrefix(*pub.LogoURL, "/api/public/status/acme/logo?v=") {
		t.Errorf("logo_url = %v", pub.LogoURL)
	}
	// One monitor up, one down; a paused one doesn't count.
	if pub.Status != OverallPartialOutage {
		t.Errorf("status %q, want partial_outage", pub.Status)
	}
	// The empty group is left out; the display name replaces a monitor's
	// own name, which shows only without one.
	var names []string
	for _, g := range pub.Groups {
		for _, m := range g.Monitors {
			names = append(names, g.Name+"/"+m.Name+"/"+m.Status)
		}
	}
	if want := []string{"Core/API/up", "Core/postgres-primary/down", "/Old/paused"}; !slices.Equal(names, want) {
		t.Errorf("monitors %v, want %v", names, want)
	}

	apiPub := pub.Groups[0].Monitors[0]
	if len(apiPub.Days) != 30 {
		t.Fatalf("%d days, want 30", len(apiPub.Days))
	}
	today := now.Truncate(day)
	if last := apiPub.Days[29].At; !last.Equal(today) {
		t.Errorf("last day %v, want today %v", last, today)
	}
	byDay := map[time.Time]PublicDay{}
	for _, d := range apiPub.Days {
		byDay[d.At] = d
	}
	if d := byDay[twoDaysAgo.Truncate(day)]; d.Checks != 2 || d.Up != 2 {
		t.Errorf("two days ago: %+v, want 2 checks, 2 up", d)
	}
	if d := byDay[now.Add(-time.Minute).Truncate(day)]; d.Checks != 1 || d.Up != 0 {
		t.Errorf("today: %+v, want 1 check, 0 up", d)
	}
	if apiPub.Uptime == nil || *apiPub.Uptime < 66.6 || *apiPub.Uptime > 66.7 {
		t.Errorf("uptime %v, want 2 of 3", apiPub.Uptime)
	}
	// Response times are hidden unless the page shows them.
	if apiPub.LatencyMs != nil {
		t.Errorf("latency %v, want null while hidden", *apiPub.LatencyMs)
	}
	for _, d := range apiPub.Days {
		if d.LatencyMs != nil {
			t.Errorf("day %v: latency %v, want null while hidden", d.At, *d.LatencyMs)
		}
	}
	dbPub := pub.Groups[0].Monitors[1]
	if dbPub.Uptime == nil || *dbPub.Uptime != 0 {
		t.Errorf("db uptime %v, want 0: the old day is outside the history", dbPub.Uptime)
	}
	if old := pub.Groups[1].Monitors[0]; old.Uptime != nil {
		t.Errorf("paused uptime %v, want null without checks", *old.Uptime)
	}

	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"show_response_times": true, "show_uptime": false}), http.StatusOK)
	got = e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	decode(t, got.body["status_page"], &pub)
	apiPub = pub.Groups[0].Monitors[0]
	if apiPub.LatencyMs == nil || *apiPub.LatencyMs < 133.3 || *apiPub.LatencyMs > 133.4 {
		t.Errorf("latency %v, want the average of 100, 300 and 0", apiPub.LatencyMs)
	}
	byDay = map[time.Time]PublicDay{}
	for _, d := range apiPub.Days {
		byDay[d.At] = d
	}
	if d := byDay[twoDaysAgo.Truncate(day)]; d.LatencyMs == nil || *d.LatencyMs != 200 {
		t.Errorf("two days ago: latency %v, want the average of 100 and 300", d.LatencyMs)
	}
	if d := byDay[now.Truncate(day).Add(-5*day)]; d.LatencyMs != nil {
		t.Errorf("a day without checks: latency %v, want null", *d.LatencyMs)
	}
	if apiPub.Uptime != nil {
		t.Errorf("uptime %v, want null while hidden", *apiPub.Uptime)
	}

	logo := e.visit(http.MethodGet, "/api/public/status/acme/logo")
	want(t, logo, http.StatusOK)
	if ct := logo.header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("logo Content-Type %q", ct)
	}
	if csp := logo.header.Get("Content-Security-Policy"); csp != imageCSP {
		t.Errorf("logo CSP %q", csp)
	}
	want(t, e.visit(http.MethodGet, "/api/public/status/acme/favicon"), http.StatusNotFound)

	// Unpublishing takes the page down at once.
	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"published": false}), http.StatusOK)
	want(t, e.visit(http.MethodGet, "/api/public/status/acme"), http.StatusNotFound)
}

func TestPublicRateLimit(t *testing.T) {
	s := &Service{publicByIP: ratelimit.New(time.Hour, 2)}
	h := s.limited(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	call := func(ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/public/status/acme", nil)
		r.Header.Set("X-Forwarded-For", ip)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for i := range 2 {
		if w := call("203.0.113.1"); w.Code != http.StatusOK {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	w := call("203.0.113.1")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("over the limit: %d, headers %v", w.Code, w.Header())
	}
	// Each address has its own limit.
	if w := call("203.0.113.2"); w.Code != http.StatusOK {
		t.Errorf("another address: %d", w.Code)
	}
}

func TestOverall(t *testing.T) {
	for _, tc := range []struct {
		statuses []string
		want     Overall
	}{
		{nil, OverallUnknown},
		{[]string{"pending", "paused", "maintenance"}, OverallUnknown},
		{[]string{"up", "paused", "pending", "maintenance"}, OverallOperational},
		{[]string{"up", "down"}, OverallPartialOutage},
		{[]string{"down", "down", "paused"}, OverallMajorOutage},
		{[]string{"up", "degraded", "pending"}, OverallDegraded},
		{[]string{"degraded"}, OverallDegraded},
		{[]string{"degraded", "down"}, OverallPartialOutage},
	} {
		if got := overall(tc.statuses); got != tc.want {
			t.Errorf("overall(%v) = %q, want %q", tc.statuses, got, tc.want)
		}
	}
}

// An open incident makes the page as a whole at least as bad as its
// impact, whatever the monitors say; it never makes it look better.
func TestOverallWithIncident(t *testing.T) {
	for _, tc := range []struct {
		monitors Overall
		impact   string
		want     Overall
	}{
		{OverallOperational, "none", OverallOperational},
		{OverallUnknown, "none", OverallUnknown},
		{OverallOperational, "minor", OverallDegraded},
		{OverallUnknown, "minor", OverallDegraded},
		{OverallOperational, "major", OverallPartialOutage},
		{OverallOperational, "critical", OverallMajorOutage},
		{OverallPartialOutage, "minor", OverallPartialOutage},
		{OverallMajorOutage, "major", OverallMajorOutage},
	} {
		if got := worse(tc.monitors, impactOverall(tc.impact)); got != tc.want {
			t.Errorf("%s with a %s incident = %q, want %q", tc.monitors, tc.impact, got, tc.want)
		}
	}
}
