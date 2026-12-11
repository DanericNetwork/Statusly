package statuspage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/incident"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// maintenanceAhead is how far ahead a page announces maintenance.
const maintenanceAhead = 7 * day

// PublicIncident is an incident as a status page shows it: never who
// wrote its updates, nor monitors that aren't on the page. Monitors are
// the display names of the affected monitors on the page, in its order.
// Updates are its timeline, newest first.
type PublicIncident struct {
	Title      string                 `json:"title"`
	Impact     string                 `json:"impact"`
	Status     string                 `json:"status"`
	StartedAt  time.Time              `json:"started_at"`
	ResolvedAt *time.Time             `json:"resolved_at"`
	Monitors   []string               `json:"monitors"`
	Updates    []PublicIncidentUpdate `json:"updates"`
}

// PublicIncidentUpdate is one entry of an incident's timeline. Message is
// Markdown.
type PublicIncidentUpdate struct {
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// PublicMaintenance is one occurrence of a maintenance window as a status
// page shows it: in effect (active) or still to come. Monitors are the
// display names of the covered monitors on the page, in its order.
type PublicMaintenance struct {
	Title       string    `json:"title"`
	Description string    `json:"description"`
	StartsAt    time.Time `json:"starts_at"`
	EndsAt      time.Time `json:"ends_at"`
	Active      bool      `json:"active"`
	Monitors    []string  `json:"monitors"`
}

// pageMonitors are the monitors on a page: each one's display name and
// place on the page.
type pageMonitors map[int64]pageMonitor

type pageMonitor struct {
	name     string
	position int
}

func pageMonitorsOf(rows []store.ListPublicStatusPageMonitorsRow) pageMonitors {
	out := make(pageMonitors, len(rows))
	for i, m := range rows {
		out[m.MonitorID] = pageMonitor{name: m.Name, position: i}
	}
	return out
}

// names returns the display names of ids, which are on the page, in the
// order given.
func (pm pageMonitors) names(ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, pm[id].name)
	}
	return out
}

// impactRank orders impacts, the mildest first; no impact at all is
// below every one.
func impactRank(impact string) int {
	return slices.Index(incident.Impacts, impact)
}

// pageIncidents reads the incidents a page shows that are open, or were
// resolved at or after since, in the order of ListStatusPageIncidents,
// with the monitors on the page each one affects, in the page's order.
func (s *Service) pageIncidents(ctx context.Context, pageID int64, since time.Time) ([]store.Incident, map[int64][]int64, error) {
	rows, err := s.q.ListStatusPageIncidents(ctx, store.ListStatusPageIncidentsParams{StatusPageID: pageID, Since: since})
	if err != nil {
		return nil, nil, fmt.Errorf("list status page incidents: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil, nil
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	links, err := s.q.ListStatusPageIncidentMonitors(ctx, store.ListStatusPageIncidentMonitorsParams{StatusPageID: pageID, IncidentIds: ids})
	if err != nil {
		return nil, nil, fmt.Errorf("list status page incident monitors: %w", err)
	}
	affects := map[int64][]int64{}
	for _, l := range links {
		affects[l.IncidentID] = append(affects[l.IncidentID], l.MonitorID)
	}
	return rows, affects, nil
}

// publicUpdates reads the timelines of the incidents in ids, newest first.
func (s *Service) publicUpdates(ctx context.Context, ids []int64) (map[int64][]PublicIncidentUpdate, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.q.ListPublicIncidentUpdates(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list public incident updates: %w", err)
	}
	out := map[int64][]PublicIncidentUpdate{}
	for _, u := range rows {
		out[u.IncidentID] = append(out[u.IncidentID], PublicIncidentUpdate{Status: u.Status, Message: u.Message, CreatedAt: u.CreatedAt.UTC()})
	}
	return out, nil
}

// publicIncident is an incident as a page shows it. Its times are in UTC,
// as every time in the public data.
func publicIncident(row store.Incident, monitorIDs []int64, onPage pageMonitors, updates []PublicIncidentUpdate) PublicIncident {
	if updates == nil {
		updates = []PublicIncidentUpdate{}
	}
	p := PublicIncident{
		Title: row.Title, Impact: row.Impact, Status: row.Status, StartedAt: row.StartedAt.UTC(),
		Monitors: onPage.names(monitorIDs), Updates: updates,
	}
	if row.ResolvedAt != nil {
		resolved := row.ResolvedAt.UTC()
		p.ResolvedAt = &resolved
	}
	return p
}

// pageWindow is a maintenance window that covers monitors on a page, with
// those monitors in the page's order.
type pageWindow struct {
	row        store.MaintenanceWindow
	monitorIDs []int64
}

// pageWindows reads the windows that are on and cover at least one
// monitor on the page, directly or through a location.
func (s *Service) pageWindows(ctx context.Context, onPage pageMonitors) ([]pageWindow, error) {
	if len(onPage) == 0 {
		return nil, nil
	}
	rows, err := s.q.ListMaintenanceWindows(ctx)
	if err != nil {
		return nil, fmt.Errorf("list maintenance windows: %w", err)
	}
	var ids []int64
	for _, r := range rows {
		if r.Enabled {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	covered, err := s.q.ListCoveredMonitors(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list covered monitors: %w", err)
	}
	covers := map[int64][]int64{}
	for _, c := range covered {
		if _, ok := onPage[c.MonitorID]; ok {
			covers[c.WindowID] = append(covers[c.WindowID], c.MonitorID)
		}
	}
	var out []pageWindow
	for _, r := range rows {
		ids := covers[r.ID]
		if len(ids) == 0 {
			continue
		}
		slices.SortFunc(ids, func(a, b int64) int { return cmp.Compare(onPage[a].position, onPage[b].position) })
		out = append(out, pageWindow{row: r, monitorIDs: ids})
	}
	return out, nil
}

// maintenanceNotice is a page's notice about a window, with the ids of the
// monitors on the page it covers.
type maintenanceNotice struct {
	public     PublicMaintenance
	monitorIDs []int64
}

// pageMaintenance returns the page's notices about maintenance at now: one
// per window that covers monitors on the page, for the occurrence in
// effect or else the next one if it starts within maintenanceAhead. Those
// in effect come first, then the soonest to start.
func (s *Service) pageMaintenance(ctx context.Context, onPage pageMonitors, now time.Time) ([]maintenanceNotice, error) {
	windows, err := s.pageWindows(ctx, onPage)
	if err != nil {
		return nil, err
	}
	var out []maintenanceNotice
	for _, w := range windows {
		occ, active, ok := maintenance.Shown(w.row, now, now.Add(maintenanceAhead))
		if !ok {
			continue
		}
		out = append(out, maintenanceNotice{
			public: PublicMaintenance{
				Title: w.row.Title, Description: w.row.Description,
				StartsAt: occ.StartsAt, EndsAt: occ.EndsAt, Active: active,
				Monitors: onPage.names(w.monitorIDs),
			},
			monitorIDs: w.monitorIDs,
		})
	}
	slices.SortStableFunc(out, func(a, b maintenanceNotice) int {
		if a.public.Active != b.public.Active {
			if a.public.Active {
				return -1
			}
			return 1
		}
		return a.public.StartsAt.Compare(b.public.StartsAt)
	})
	return out, nil
}
