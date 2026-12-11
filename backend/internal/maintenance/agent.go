package maintenance

import (
	"context"
	"fmt"
	"slices"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// agentWallLayout is how an agent gets a window's start: a wall-clock time
// in its time zone, to the second.
const agentWallLayout = "2006-01-02T15:04:05"

// AgentWindows returns the windows an agent applies itself, so it sends no
// alerts of its own for a monitor in maintenance: every enabled window in
// effect or still to come that covers any of monitorIDs (the agent's
// monitors), directly or through their location, with the ones it covers.
func (s *Service) AgentWindows(ctx context.Context, monitorIDs []int64) ([]agentapi.MaintenanceWindow, error) {
	out := []agentapi.MaintenanceWindow{}
	if len(monitorIDs) == 0 {
		return out, nil
	}
	rows, err := s.q.ListMaintenanceWindows(ctx)
	if err != nil {
		return nil, fmt.Errorf("read windows: %w", err)
	}
	now := s.now()
	byID := map[int64]int{}
	var ids []int64
	for _, row := range rows {
		r, ok := ruleOf(row)
		if !ok || !row.Enabled {
			continue
		}
		_, active := inEffect(row, now)
		_, upcoming := r.Next(now)
		if !active && !upcoming {
			continue
		}
		w := agentapi.MaintenanceWindow{
			ID: row.ID, Title: row.Title, Recurrence: row.Recurrence,
			StartsAt: row.StartsAt.Format(agentWallLayout), DurationMinutes: row.DurationMinutes,
			Weekdays: row.Weekdays, TimeZone: row.TimeZone, EndedOccurrence: row.EndedOccurrence,
			MonitorIDs: []int64{},
		}
		if w.Weekdays == nil {
			w.Weekdays = []int32{}
		}
		if row.DayOfMonth != nil {
			w.DayOfMonth = *row.DayOfMonth
		}
		byID[row.ID] = len(out)
		out = append(out, w)
		ids = append(ids, row.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	covered, err := s.q.ListCoveredMonitors(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read covered monitors: %w", err)
	}
	for _, c := range covered {
		if slices.Contains(monitorIDs, c.MonitorID) {
			w := &out[byID[c.WindowID]]
			w.MonitorIDs = append(w.MonitorIDs, c.MonitorID)
		}
	}
	return slices.DeleteFunc(out, func(w agentapi.MaintenanceWindow) bool { return len(w.MonitorIDs) == 0 }), nil
}
