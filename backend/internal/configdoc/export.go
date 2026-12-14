package configdoc

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Fallback refs, for a name without letters or digits. A file made
// elsewhere, such as from Uptime Kuma, makes its refs with these.
const (
	MonitorFallback = "monitor"
	ChannelFallback = "channel"
	WindowFallback  = "maintenance"
)

// Deps are the services an import writes through. An export needs only
// the pool and the secret settings of the types, from Monitors and
// Channels.
type Deps struct {
	Pool     *pgxpool.Pool
	Monitors *monitor.Service
	Channels *notification.Service
	Pages    *statuspage.Service
	Windows  *maintenance.Service
}

// catalog is what an instance holds, with the refs of its objects.
type catalog struct {
	agentByName  map[string]int64  // by lower-case name
	agentAtPlace map[string]string // agent names by location

	monitors   []store.Monitor // by id
	monitorRef map[int64]string
	monitorID  map[string]int64

	channels   []store.NotificationChannel // by id
	channelRef map[int64]string
	channelID  map[string]int64

	pages  []store.StatusPage // by id
	pageID map[string]int64

	windows   []store.MaintenanceWindow // by id
	windowRef map[int64]string
	windowID  map[string]int64
}

func byID[T any](rows []T, id func(T) int64) {
	slices.SortFunc(rows, func(a, b T) int { return cmp.Compare(id(a), id(b)) })
}

// loadCatalog reads the catalog through q. Monitors that check an agent's
// host have refs, so a page can show them, but the agent owns them.
func loadCatalog(ctx context.Context, q *store.Queries) (*catalog, error) {
	c := &catalog{agentByName: map[string]int64{}, agentAtPlace: map[string]string{}}
	agents, err := q.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range agents {
		c.agentByName[strings.ToLower(a.Name)] = a.ID
		c.agentAtPlace[monitor.AgentLocation(a.ID)] = a.Name
	}

	if c.monitors, err = q.ListMonitors(ctx); err != nil {
		return nil, err
	}
	byID(c.monitors, func(m store.Monitor) int64 { return m.ID })
	c.monitorRef, c.monitorID = refMaps(c.monitors, func(m store.Monitor) (int64, string) { return m.ID, m.Name }, MonitorFallback)

	if c.channels, err = q.ListNotificationChannels(ctx); err != nil {
		return nil, err
	}
	byID(c.channels, func(ch store.NotificationChannel) int64 { return ch.ID })
	c.channelRef, c.channelID = refMaps(c.channels, func(ch store.NotificationChannel) (int64, string) { return ch.ID, ch.Name }, ChannelFallback)

	if c.pages, err = q.ListStatusPages(ctx); err != nil {
		return nil, err
	}
	byID(c.pages, func(p store.StatusPage) int64 { return p.ID })
	c.pageID = make(map[string]int64, len(c.pages))
	for _, p := range c.pages {
		c.pageID[p.Slug] = p.ID
	}

	if c.windows, err = q.ListMaintenanceWindows(ctx); err != nil {
		return nil, err
	}
	byID(c.windows, func(w store.MaintenanceWindow) int64 { return w.ID })
	c.windowRef, c.windowID = refMaps(c.windows, func(w store.MaintenanceWindow) (int64, string) { return w.ID, w.Title }, WindowFallback)
	return c, nil
}

// refMaps gives rows, in order, their refs.
func refMaps[T any](rows []T, of func(T) (int64, string), fallback string) (map[int64]string, map[string]int64) {
	names := make([]string, len(rows))
	for i, r := range rows {
		_, names[i] = of(r)
	}
	refs := Refs(names, fallback)
	toRef := make(map[int64]string, len(rows))
	toID := make(map[string]int64, len(rows))
	for i, r := range rows {
		id, _ := of(r)
		toRef[id] = refs[i]
		toID[refs[i]] = id
	}
	return toRef, toID
}

// Export reads the config of the instance, in one snapshot. Objects come
// in the order they were made, so their refs come out the same when the
// file is imported into an empty instance.
func Export(ctx context.Context, d Deps) (Document, error) {
	doc := Document{Format: Format}
	err := pgx.BeginTxFunc(ctx, d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		doc, err = export(ctx, d, store.New(tx))
		return err
	})
	return doc, err
}

func export(ctx context.Context, d Deps, q *store.Queries) (Document, error) {
	doc := Document{
		Format: Format, Monitors: []Monitor{}, StatusPages: []StatusPage{}, Channels: []Channel{},
		MaintenanceWindows: []MaintenanceWindow{},
	}
	c, err := loadCatalog(ctx, q)
	if err != nil {
		return doc, err
	}

	for _, ch := range c.channels {
		config, err := stripSecrets(ch.Config, d.Channels.SecretPaths(ch.Type), true)
		if err != nil {
			return doc, err
		}
		doc.Channels = append(doc.Channels, Channel{
			Ref: c.channelRef[ch.ID], Name: ch.Name, Type: ch.Type, Config: mustJSON(config),
			IsDefault: new(ch.IsDefault), Enabled: new(ch.Enabled),
		})
	}

	locations, err := q.ListMonitorLocationNames(ctx)
	if err != nil {
		return doc, err
	}
	where := map[int64][]string{}
	for _, l := range locations {
		where[l.MonitorID] = append(where[l.MonitorID], l.Location)
	}
	links, err := q.ListMonitorChannelLinks(ctx)
	if err != nil {
		return doc, err
	}
	linked := map[int64][]int64{}
	for _, l := range links {
		linked[l.MonitorID] = append(linked[l.MonitorID], l.ChannelID)
	}
	for _, m := range c.monitors {
		if m.HostOfAgent != nil {
			continue
		}
		config, err := stripSecrets(m.Config, d.Monitors.SecretPaths(m.Type), true)
		if err != nil {
			return doc, err
		}
		master, agents := c.locationNames(where[m.ID])
		channels := c.channelRefs(linked[m.ID])
		tags := m.Tags
		if tags == nil {
			tags = []string{}
		}
		doc.Monitors = append(doc.Monitors, Monitor{
			Ref: c.monitorRef[m.ID], Name: m.Name, Type: m.Type, Config: mustJSON(config),
			IntervalSeconds: new(m.IntervalSeconds), TimeoutSeconds: new(m.TimeoutSeconds), Retries: new(m.Retries),
			Paused: new(m.Paused), Tags: &tags, Master: &master, Agents: &agents,
			Confirmation: new(m.Confirmation), PublicURL: m.PublicUrl, Channels: &channels,
		})
	}

	for _, p := range c.pages {
		groups, err := c.layout(ctx, q, p.ID)
		if err != nil {
			return doc, err
		}
		doc.StatusPages = append(doc.StatusPages, StatusPage{
			Ref: p.Slug, Title: p.Title, Description: new(p.Description), Style: new(p.Style), AccentColor: p.AccentColor,
			Theme: new(p.Theme), ShowUptime: new(p.ShowUptime), ShowResponseTimes: new(p.ShowResponseTimes),
			HistoryDays: new(int(p.HistoryDays)), HeaderHTML: new(p.HeaderHtml), FooterHTML: new(p.FooterHtml),
			Published: new(p.Published), Noindex: new(p.Noindex), CustomCSS: new(p.CustomCss), AllowExternal: new(p.AllowExternalResources),
			PasswordProtected: new(p.PasswordProtected), Groups: &groups,
		})
	}

	targets, err := q.ListMaintenanceTargets(ctx)
	if err != nil {
		return doc, err
	}
	covers := map[int64][]store.MaintenanceMonitor{}
	for _, t := range targets {
		covers[t.WindowID] = append(covers[t.WindowID], t)
	}
	for _, w := range c.windows {
		doc.MaintenanceWindows = append(doc.MaintenanceWindows, c.window(w, covers[w.ID]))
	}
	return doc, nil
}

// locationNames splits where a monitor runs into the master and the names
// of its agents, sorted.
func (c *catalog) locationNames(locations []string) (master bool, agents []string) {
	agents = []string{}
	for _, l := range locations {
		if l == monitor.LocationMaster {
			master = true
			continue
		}
		if name, ok := c.agentAtPlace[l]; ok {
			agents = append(agents, name)
		}
	}
	slices.SortFunc(agents, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return master, agents
}

// channelRefs returns the refs of channel ids, sorted.
func (c *catalog) channelRefs(ids []int64) []string {
	refs := []string{}
	for _, id := range ids {
		if ref, ok := c.channelRef[id]; ok {
			refs = append(refs, ref)
		}
	}
	slices.Sort(refs)
	return refs
}

// layout returns a page's groups, with monitors by ref.
func (c *catalog) layout(ctx context.Context, q *store.Queries, pageID int64) ([]Group, error) {
	rows, err := q.ListStatusPageLayout(ctx, pageID)
	if err != nil {
		return nil, err
	}
	groups := []Group{}
	var last int64
	for _, row := range rows {
		if len(groups) == 0 || row.GroupID != last {
			groups = append(groups, Group{Name: row.GroupName, Monitors: []PageMonitor{}})
			last = row.GroupID
		}
		if row.MonitorID == nil {
			continue
		}
		g := &groups[len(groups)-1]
		g.Monitors = append(g.Monitors, PageMonitor{Monitor: c.monitorRef[*row.MonitorID], DisplayName: row.DisplayName,
			ShowURL: row.ShowUrl != nil && *row.ShowUrl})
	}
	return groups, nil
}

// window returns a window as the file holds it.
func (c *catalog) window(w store.MaintenanceWindow, targets []store.MaintenanceMonitor) MaintenanceWindow {
	out := MaintenanceWindow{
		Ref: c.windowRef[w.ID], Title: w.Title, Description: new(w.Description), Recurrence: new(w.Recurrence),
		StartsAt: maintenance.FormatWall(w.StartsAt), DurationMinutes: new(int(w.DurationMinutes)),
		TimeZone: new(w.TimeZone), Enabled: new(w.Enabled), Notify: new(w.Notify),
	}
	if len(w.Weekdays) > 0 {
		days := make([]int, len(w.Weekdays))
		for i, d := range w.Weekdays {
			days[i] = int(d)
		}
		out.Weekdays = &days
	}
	if w.DayOfMonth != nil {
		out.DayOfMonth = new(int(*w.DayOfMonth))
	}
	monitors := []string{}
	var locations []string
	for _, t := range targets {
		switch {
		case t.MonitorID != nil:
			if ref, ok := c.monitorRef[*t.MonitorID]; ok {
				monitors = append(monitors, ref)
			}
		case t.Location != nil:
			locations = append(locations, *t.Location)
		}
	}
	slices.Sort(monitors)
	master, agents := c.locationNames(locations)
	out.Monitors, out.Master, out.Agents = &monitors, &master, &agents
	return out
}

// mustJSON encodes a decoded config, which always encodes.
func mustJSON(v map[string]any) json.RawMessage {
	out, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return out
}
