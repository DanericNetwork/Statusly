package statuspage

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The public routes' rate limit per client IP. A visitor's page loads the
// data twice (the web app's check that the page exists, then the page) and
// refreshes it every 30 seconds; the burst leaves room for an office of
// visitors behind one address and for the images.
const (
	publicEveryIP = 250 * time.Millisecond
	publicBurstIP = 120
)

// publicCacheControl lets browsers and a CDN in front keep a public answer
// as long as the page waits between refreshes.
const publicCacheControl = "public, max-age=30"

// publicImageCacheControl is longer: an image's URL changes with every
// upload (?v=), so a kept one is never out of date for long.
const publicImageCacheControl = "public, max-age=86400"

const day = 24 * time.Hour

// Overall is the state of a page as a whole, from its monitors and its
// open incidents.
type Overall string

// The overall states, the mildest first. Unknown is a page none of whose
// monitors is up or down yet, and without an open incident that says more.
const (
	OverallUnknown       Overall = "unknown"
	OverallOperational   Overall = "operational"
	OverallDegraded      Overall = "degraded"
	OverallPartialOutage Overall = "partial_outage"
	OverallMajorOutage   Overall = "major_outage"
)

// overallOrder ranks the overall states, the mildest first.
var overallOrder = []Overall{OverallUnknown, OverallOperational, OverallDegraded, OverallPartialOutage, OverallMajorOutage}

// worse returns the worse of two overall states.
func worse(a, b Overall) Overall {
	if slices.Index(overallOrder, b) > slices.Index(overallOrder, a) {
		return b
	}
	return a
}

// overall is operational while every monitor that is up, degraded or down
// is up, degraded when some are degraded and none is down, a major outage
// when all of them are down, and a partial outage in between. Pending,
// paused and maintenance monitors don't count. The web app's preview
// computes the same (overallStatus in lib/public-status.ts).
func overall(statuses []string) Overall {
	var known, down, degraded int
	for _, s := range statuses {
		switch s {
		case monitor.StatusUp:
			known++
		case monitor.StatusDegraded:
			known++
			degraded++
		case monitor.StatusDown:
			known++
			down++
		}
	}
	switch {
	case known == 0:
		return OverallUnknown
	case down == 0 && degraded == 0:
		return OverallOperational
	case down == 0:
		return OverallDegraded
	case down == known:
		return OverallMajorOutage
	default:
		return OverallPartialOutage
	}
}

// OverallOf is the overall state of monitors with these statuses, by the
// rule of a page without incidents. Displays use it.
func OverallOf(statuses []string) Overall {
	return overall(statuses)
}

// WithImpact is an overall state made worse by an open incident with
// impact, by the rule of a page. Displays use it.
func WithImpact(o Overall, impact string) Overall {
	return worse(o, impactOverall(impact))
}

// impactOverall is the overall state an open incident with impact calls
// for, whatever its monitors say: an incident is what people know before
// the checks do. An incident without impact changes nothing.
func impactOverall(impact string) Overall {
	switch impact {
	case "minor":
		return OverallDegraded
	case "major":
		return OverallPartialOutage
	case "critical":
		return OverallMajorOutage
	default:
		return OverallUnknown
	}
}

// PublicPage is a published page as anyone may see it. It holds only what
// the page shows: never a monitor's own settings, URL, host or check
// messages, nor anything about drafts. Uptime and response times are null
// when the page hides them.
type PublicPage struct {
	Title             string              `json:"title"`
	Description       string              `json:"description"`
	HeaderHTML        string              `json:"header_html"`
	FooterHTML        string              `json:"footer_html"`
	Style             Style               `json:"style"`
	Theme             string              `json:"theme"`
	AccentColor       *string             `json:"accent_color"`
	ShowUptime        bool                `json:"show_uptime"`
	ShowResponseTimes bool                `json:"show_response_times"`
	HistoryDays       int                 `json:"history_days"`
	Noindex           bool                `json:"noindex"`
	LogoURL           *string             `json:"logo_url"`
	FaviconURL        *string             `json:"favicon_url"`
	CustomCSSURL      *string             `json:"custom_css_url"`
	Status            Overall             `json:"status"`
	Incidents         []PublicIncident    `json:"incidents"`
	Maintenance       []PublicMaintenance `json:"maintenance"`
	Groups            []PublicGroup       `json:"groups"`
}

// PublicGroup is a group of a public page; groups without monitors are
// left out. An empty name shows the monitors without a heading.
type PublicGroup struct {
	Name     string          `json:"name"`
	Monitors []PublicMonitor `json:"monitors"`
}

// PublicMonitor is one monitor on a public page: its display name, or its
// own name when the page sets none, its status, and its history over the
// page's days. Uptime is a percentage of the checks that were up, and the
// response time an average in milliseconds; each is null without checks.
// IncidentImpact is the worst impact of the page's open incidents that
// affect the monitor, or null. URL is the address the monitor checks, null
// unless the page shows it.
type PublicMonitor struct {
	Name           string      `json:"name"`
	URL            *string     `json:"url"`
	Status         string      `json:"status"`
	IncidentImpact *string     `json:"incident_impact"`
	Uptime         *float64    `json:"uptime"`
	LatencyMs      *float64    `json:"latency_ms"`
	Days           []PublicDay `json:"days"`
}

// PublicDay is one UTC day of a monitor's history. A day without checks,
// such as paused time or one before the monitor existed, has zeros. The
// response time is the day's average in milliseconds, for the cards
// style's sparkline; null when none was measured. DownSeconds is how long
// the monitor's status was down that day, from its status changes, so a
// failed check its retries absorbed doesn't count and an outage counts
// for as long as it lasted. Incidents are the page's incidents that
// affected the monitor that day.
type PublicDay struct {
	At          time.Time           `json:"at"`
	Checks      int32               `json:"checks"`
	Up          int32               `json:"up"`
	DownSeconds int64               `json:"down_seconds"`
	LatencyMs   *float64            `json:"latency_ms"`
	Incidents   []PublicDayIncident `json:"incidents"`
}

// PublicDayIncident is an incident as a day of the history names it.
type PublicDayIncident struct {
	Title  string `json:"title"`
	Impact string `json:"impact"`
}

// publicRoutes are the routes anyone may call: a published page's data,
// its history and its images, and the unlock of a protected page. They
// need no session or CSRF token, and are limited per client IP.
func (s *Service) publicRoutes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/public/status/{slug}":            s.limited(s.servePublic),
		"GET /api/public/status/{slug}/history":    s.limited(s.serveHistory),
		"GET /api/public/status/{slug}/logo":       s.limited(s.servePublicImage(kindLogo)),
		"GET /api/public/status/{slug}/favicon":    s.limited(s.servePublicImage(kindFavicon)),
		"GET /api/public/status/{slug}/custom.css": s.limited(s.serveCustomCSS),
		"POST /api/public/status/{slug}/unlock":    s.limited(s.serveUnlock),
	}
}

// limited answers 429 to a client IP over the public rate limit.
func (s *Service) limited(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip, ok := clientip.From(r); ok {
			if allowed, wait := s.publicByIP.Allow(ip.String()); !allowed {
				w.Header().Set("Cache-Control", "no-store")
				secs := int64((wait + time.Second - 1) / time.Second)
				w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
				writeError(w, http.StatusTooManyRequests, apiError{Error: "Too many requests. Slow down and try again."})
				return
			}
		}
		h(w, r)
	})
}

// published reads the published page at the request's slug. A draft is as
// unknown as a slug no page has: it answers 404, and false. So does any
// other failure, with its own answer.
func (s *Service) published(w http.ResponseWriter, r *http.Request) (store.StatusPage, bool) {
	row, err := s.q.GetPublishedStatusPage(r.Context(), r.PathValue("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		w.Header().Set("Cache-Control", "no-store")
		writeNotFound(w)
		return row, false
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("get published status page: %w", err))
		return row, false
	}
	return row, true
}

// servePublic answers with a published page's public data, or with what
// its password prompt shows to a visitor without access. HEAD only says
// whether the page is there, without reading its monitors, for the web
// app's check before it renders the page.
func (s *Service) servePublic(w http.ResponseWriter, r *http.Request) {
	row, ok := s.published(w, r)
	if !ok {
		return
	}
	w.Header().Set(ExternalResourcesHeader, externalResources(row.AllowExternalResources))
	if r.Method == http.MethodHead {
		w.Header().Set("Cache-Control", publicCacheControl)
		w.WriteHeader(http.StatusOK)
		return
	}
	if !s.unlocked(w, r, row) {
		return
	}
	page, err := s.publicPage(r, row)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", dataCacheControl(row))
	writeJSON(w, http.StatusOK, map[string]PublicPage{"status_page": page})
}

// publicPage reads the public data of a published page.
func (s *Service) publicPage(r *http.Request, row store.StatusPage) (PublicPage, error) {
	ctx := r.Context()
	now := s.now()
	images, err := s.q.ListStatusPageImageInfo(ctx, &row.ID)
	if err != nil {
		return PublicPage{}, fmt.Errorf("list status page images: %w", err)
	}
	monitors, err := s.q.ListPublicStatusPageMonitors(ctx, row.ID)
	if err != nil {
		return PublicPage{}, fmt.Errorf("list status page monitors: %w", err)
	}
	// The current UTC day and the history_days - 1 before it.
	days := int(row.HistoryDays)
	from := now.UTC().Truncate(day).Add(-time.Duration(days-1) * day)
	rollups, err := s.q.ListStatusPageDailyRollups(ctx, store.ListStatusPageDailyRollupsParams{StatusPageID: row.ID, Since: from})
	if err != nil {
		return PublicPage{}, fmt.Errorf("list status page rollups: %w", err)
	}
	events, err := s.q.ListStatusPageMonitorEvents(ctx, store.ListStatusPageMonitorEventsParams{StatusPageID: row.ID, Since: from})
	if err != nil {
		return PublicPage{}, fmt.Errorf("list status page monitor events: %w", err)
	}
	onPage := pageMonitorsOf(monitors)
	// Every incident open during the days shown, for the days' tooltips;
	// the open ones are also the page's notices.
	incidents, affects, err := s.pageIncidents(ctx, row.ID, from)
	if err != nil {
		return PublicPage{}, err
	}
	var openIDs []int64
	for _, inc := range incidents {
		if inc.ResolvedAt == nil {
			openIDs = append(openIDs, inc.ID)
		}
	}
	updates, err := s.publicUpdates(ctx, openIDs)
	if err != nil {
		return PublicPage{}, err
	}
	notices, err := s.pageMaintenance(ctx, onPage, now)
	if err != nil {
		return PublicPage{}, err
	}

	p := PublicPage{
		Title:             row.Title,
		Description:       row.Description,
		HeaderHTML:        SanitizeHTML(row.HeaderHtml),
		FooterHTML:        SanitizeHTML(row.FooterHtml),
		Style:             Style(row.Style),
		Theme:             row.Theme,
		AccentColor:       row.AccentColor,
		ShowUptime:        row.ShowUptime,
		ShowResponseTimes: row.ShowResponseTimes,
		HistoryDays:       days,
		Noindex:           row.Noindex || row.PasswordProtected,
		CustomCSSURL:      customCSSURL(row.Slug, row.CustomCss),
		Incidents:         []PublicIncident{},
		Maintenance:       []PublicMaintenance{},
		Groups:            []PublicGroup{},
	}
	p.LogoURL, p.FaviconURL = publicImageURLs(row.Slug, images)

	// What the open incidents and the maintenance in effect say about
	// each monitor, and the incidents of each monitor's days.
	impacts := map[int64]string{}
	dayIncidents := map[int64][][]PublicDayIncident{}
	for _, inc := range incidents {
		open := inc.ResolvedAt == nil
		if open {
			p.Incidents = append(p.Incidents, publicIncident(inc, affects[inc.ID], onPage, updates[inc.ID]))
		}
		first, last, ok := daySpan(inc, from, days, now)
		for _, id := range affects[inc.ID] {
			if open && impactRank(inc.Impact) > impactRank(impacts[id]) {
				impacts[id] = inc.Impact
			}
			if !ok {
				continue
			}
			if dayIncidents[id] == nil {
				dayIncidents[id] = make([][]PublicDayIncident, days)
			}
			for i := first; i <= last; i++ {
				dayIncidents[id][i] = append(dayIncidents[id][i], PublicDayIncident{Title: inc.Title, Impact: inc.Impact})
			}
		}
	}
	inMaintenance := map[int64]bool{}
	for _, n := range notices {
		p.Maintenance = append(p.Maintenance, n.public)
		if n.public.Active {
			for _, id := range n.monitorIDs {
				inMaintenance[id] = true
			}
		}
	}

	byMonitor := make(map[int64][]store.ListStatusPageDailyRollupsRow, len(monitors))
	for _, c := range rollups {
		byMonitor[c.MonitorID] = append(byMonitor[c.MonitorID], c)
	}
	eventsOf := make(map[int64][]store.ListStatusPageMonitorEventsRow, len(monitors))
	for _, ev := range events {
		eventsOf[ev.MonitorID] = append(eventsOf[ev.MonitorID], ev)
	}
	statuses := make([]string, 0, len(monitors))
	var last int64
	for _, m := range monitors {
		if len(p.Groups) == 0 || m.GroupID != last {
			p.Groups = append(p.Groups, PublicGroup{Name: m.GroupName, Monitors: []PublicMonitor{}})
			last = m.GroupID
		}
		// A window in effect shows at once, also before the windows are
		// applied to the monitors, so the notice and the monitor agree.
		if inMaintenance[m.MonitorID] && m.Status != monitor.StatusPaused {
			m.Status = monitor.StatusMaintenance
		}
		pm := publicMonitor(m, byMonitor[m.MonitorID], from, days)
		if impact, ok := impacts[m.MonitorID]; ok {
			pm.IncidentImpact = &impact
		}
		for i, list := range dayIncidents[m.MonitorID] {
			if list != nil {
				pm.Days[i].Incidents = list
			}
		}
		for i, down := range downTime(eventsOf[m.MonitorID], from, days, now) {
			pm.Days[i].DownSeconds = int64(down / time.Second)
		}
		if m.ShowUrl {
			pm.URL = monitor.PublicURL(m.Type, m.Config, m.PublicUrl)
		}
		if !row.ShowUptime {
			pm.Uptime = nil
		}
		if !row.ShowResponseTimes {
			pm.LatencyMs = nil
			for i := range pm.Days {
				pm.Days[i].LatencyMs = nil
			}
		}
		g := &p.Groups[len(p.Groups)-1]
		g.Monitors = append(g.Monitors, pm)
		statuses = append(statuses, m.Status)
	}
	p.Status = overall(statuses)
	for _, inc := range p.Incidents {
		p.Status = worse(p.Status, impactOverall(inc.Impact))
	}
	return p, nil
}

// daySpan returns the first and last of the days shown (from on, days of
// them) that an incident was open on, or false when it wasn't open on any.
// An open incident runs until now.
func daySpan(inc store.Incident, from time.Time, days int, now time.Time) (first, last int, ok bool) {
	end := now
	if inc.ResolvedAt != nil {
		end = *inc.ResolvedAt
	}
	if end.Before(from) {
		return 0, 0, false
	}
	first = 0
	if inc.StartedAt.After(from) {
		first = int(inc.StartedAt.Sub(from) / day)
	}
	last = min(int(end.Sub(from)/day), days-1)
	if first > last {
		return 0, 0, false
	}
	return first, last, true
}

// downTime returns how long a monitor was down on each of the days shown
// (from on, days of them), from its status changes in order: the last
// one before from, if any, gives the status the days start with. Down
// lasts until the next change, whatever it changes to, as an outage on the
// monitor page does; a monitor down now is down until now. Without
// changes it returns nil: never down.
func downTime(events []store.ListStatusPageMonitorEventsRow, from time.Time, days int, now time.Time) []time.Duration {
	if len(events) == 0 {
		return nil
	}
	out := make([]time.Duration, days)
	end := from.Add(time.Duration(days) * day)
	add := func(start, stop time.Time) {
		start, stop = later(start, from), earlier(stop, end)
		for start.Before(stop) {
			i := int(start.Sub(from) / day)
			next := earlier(from.Add(time.Duration(i+1)*day), stop)
			out[i] += next.Sub(start)
			start = next
		}
	}
	var downSince *time.Time
	for _, ev := range events {
		if downSince != nil {
			add(*downSince, ev.At)
			downSince = nil
		}
		if ev.ToStatus == monitor.StatusDown {
			downSince = &ev.At
		}
	}
	if downSince != nil {
		add(*downSince, now)
	}
	return out
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// publicMonitor builds a monitor's public history from its daily rollups
// from from on: one day per day of the page, every day there.
func publicMonitor(m store.ListPublicStatusPageMonitorsRow, rollups []store.ListStatusPageDailyRollupsRow, from time.Time, days int) PublicMonitor {
	pm := PublicMonitor{Name: m.Name, Status: m.Status, Days: make([]PublicDay, days)}
	for i := range pm.Days {
		pm.Days[i].At = from.Add(time.Duration(i) * day)
		pm.Days[i].Incidents = []PublicDayIncident{}
	}
	var checks, up int64
	var latencySum float64
	var latencyCount int64
	for _, c := range rollups {
		i := int(c.BucketStart.Sub(from) / day)
		if i < 0 || i >= days {
			continue
		}
		pm.Days[i].Checks, pm.Days[i].Up = c.Checks, c.Up
		checks += int64(c.Checks)
		up += int64(c.Up)
		if c.LatencyAvgMs != nil && c.LatencyCount > 0 {
			pm.Days[i].LatencyMs = c.LatencyAvgMs
			latencySum += *c.LatencyAvgMs * float64(c.LatencyCount)
			latencyCount += int64(c.LatencyCount)
		}
	}
	if checks > 0 {
		uptime := 100 * float64(up) / float64(checks)
		pm.Uptime = &uptime
	}
	if latencyCount > 0 {
		avg := latencySum / float64(latencyCount)
		pm.LatencyMs = &avg
	}
	return pm
}

// publicImageURLs are the public addresses of a page's logo and favicon,
// with ?v= the upload's time, or nil for one it doesn't have.
func publicImageURLs(slug string, images []store.ListStatusPageImageInfoRow) (logo, favicon *string) {
	for _, img := range images {
		url := fmt.Sprintf("/api/public/status/%s/%s?v=%d", slug, img.Kind, img.UpdatedAt.UnixMilli())
		switch imageKind(img.Kind) {
		case kindLogo:
			logo = &url
		case kindFavicon:
			favicon = &url
		}
	}
	return logo, favicon
}

// servePublicImage answers with a published page's logo or favicon.
func (s *Service) servePublicImage(kind imageKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		img, err := s.q.GetPublishedStatusPageImage(r.Context(), store.GetPublishedStatusPageImageParams{
			Slug: r.PathValue("slug"), Kind: string(kind),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			w.Header().Set("Cache-Control", "no-store")
			writeNotFound(w)
			return
		}
		if err != nil {
			s.internalError(w, r, fmt.Errorf("get published status page %s: %w", kind, err))
			return
		}
		w.Header().Set("Cache-Control", publicImageCacheControl)
		writeImage(w, img.ContentType, img.Data)
	}
}
