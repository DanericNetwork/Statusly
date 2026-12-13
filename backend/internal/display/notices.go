package display

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// maintenanceAhead is how far ahead a screen shows maintenance that hasn't
// begun: a wall screen is about today, so less than a status page's week.
const maintenanceAhead = 24 * time.Hour

// ScreenIncident is an open incident that affects a monitor on the display.
// Monitors are the keys of the monitors it affects. Update is its newest
// update, as a status page shows it: without its author.
type ScreenIncident struct {
	Title     string                `json:"title"`
	Impact    string                `json:"impact"`
	Status    string                `json:"status"`
	StartedAt time.Time             `json:"started_at"`
	Update    *ScreenIncidentUpdate `json:"update"`
	Monitors  []int                 `json:"monitors"`
}

// ScreenIncidentUpdate is an incident's newest update. Message is Markdown.
type ScreenIncidentUpdate struct {
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// ScreenMaintenance is maintenance that covers a monitor on the display:
// the occurrence in effect, or the next one if it starts within
// maintenanceAhead. Active says which; a screen also works it out from the
// times, as a window begins and ends without a change to the data.
type ScreenMaintenance struct {
	Title       string    `json:"title"`
	Description string    `json:"description"`
	StartsAt    time.Time `json:"starts_at"`
	EndsAt      time.Time `json:"ends_at"`
	Active      bool      `json:"active"`
	Monitors    []int     `json:"monitors"`
}

// screenNotices are a display's open incidents and its maintenance.
type screenNotices struct {
	incidents   []ScreenIncident
	maintenance []ScreenMaintenance
}

// notices reads the open incidents and the maintenance of a display's
// monitors. keys gives the keys of each monitor on the display. A public
// display shows only incidents that are published on a status page.
func (s *Service) notices(ctx context.Context, row store.Display, keys map[int64][]int) (screenNotices, error) {
	out := screenNotices{incidents: []ScreenIncident{}, maintenance: []ScreenMaintenance{}}
	if len(keys) == 0 {
		return out, nil
	}
	incidents, err := s.q.ListDisplayIncidents(ctx, store.ListDisplayIncidentsParams{DisplayID: row.ID, PublishedOnly: !internal(row)})
	if err != nil {
		return out, fmt.Errorf("list display incidents: %w", err)
	}
	if len(incidents) > 0 {
		ids := make([]int64, len(incidents))
		for i, inc := range incidents {
			ids[i] = inc.ID
		}
		affects, err := s.q.ListDisplayIncidentMonitors(ctx, store.ListDisplayIncidentMonitorsParams{IncidentIds: ids, DisplayID: row.ID})
		if err != nil {
			return out, fmt.Errorf("list display incident monitors: %w", err)
		}
		monitors := map[int64][]int64{}
		for _, a := range affects {
			monitors[a.IncidentID] = append(monitors[a.IncidentID], a.MonitorID)
		}
		latest, err := s.q.ListLatestIncidentUpdates(ctx, ids)
		if err != nil {
			return out, fmt.Errorf("list incident updates: %w", err)
		}
		updates := map[int64]*ScreenIncidentUpdate{}
		for _, u := range latest {
			updates[u.IncidentID] = &ScreenIncidentUpdate{Status: u.Status, Message: u.Message, CreatedAt: u.CreatedAt.UTC()}
		}
		for _, inc := range incidents {
			out.incidents = append(out.incidents, ScreenIncident{
				Title: inc.Title, Impact: inc.Impact, Status: inc.Status, StartedAt: inc.StartedAt.UTC(),
				Update: updates[inc.ID], Monitors: keysOf(monitors[inc.ID], keys),
			})
		}
	}

	out.maintenance, err = s.maintenanceNotices(ctx, keys)
	return out, err
}

// maintenanceNotices returns one notice per window that is on and covers a
// monitor on the display, in effect first, then the soonest to start.
func (s *Service) maintenanceNotices(ctx context.Context, keys map[int64][]int) ([]ScreenMaintenance, error) {
	out := []ScreenMaintenance{}
	rows, err := s.q.ListMaintenanceWindows(ctx)
	if err != nil {
		return out, fmt.Errorf("list maintenance windows: %w", err)
	}
	var ids []int64
	for _, r := range rows {
		if r.Enabled {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	covered, err := s.q.ListCoveredMonitors(ctx, ids)
	if err != nil {
		return out, fmt.Errorf("list covered monitors: %w", err)
	}
	covers := map[int64][]int64{}
	for _, c := range covered {
		if _, ok := keys[c.MonitorID]; ok {
			covers[c.WindowID] = append(covers[c.WindowID], c.MonitorID)
		}
	}
	now := s.now()
	for _, r := range rows {
		if len(covers[r.ID]) == 0 {
			continue
		}
		occ, active, ok := maintenance.Shown(r, now, now.Add(maintenanceAhead))
		if !ok {
			continue
		}
		out = append(out, ScreenMaintenance{
			Title: r.Title, Description: r.Description, StartsAt: occ.StartsAt, EndsAt: occ.EndsAt, Active: active,
			Monitors: keysOf(covers[r.ID], keys),
		})
	}
	slices.SortStableFunc(out, func(a, b ScreenMaintenance) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		return a.StartsAt.Compare(b.StartsAt)
	})
	return out, nil
}

// keysOf returns the keys of monitors on the display, in the display's
// order.
func keysOf(ids []int64, keys map[int64][]int) []int {
	out := []int{}
	for _, id := range ids {
		out = append(out, keys[id]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// worsened is a display's overall status made worse by its open incidents,
// as on a status page.
func worsened(status statuspage.Overall, incidents []ScreenIncident) statuspage.Overall {
	for _, inc := range incidents {
		status = statuspage.WithImpact(status, inc.Impact)
	}
	return status
}
