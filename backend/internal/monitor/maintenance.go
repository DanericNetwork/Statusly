package monitor

import (
	"context"
	"errors"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// EnterMaintenance puts a monitor in maintenance, in q's transaction, with
// an event that says why (such as the window's title) and NOTIFY
// monitor_state. A paused monitor stays paused, and a deleted one or one
// already in maintenance is left alone. It returns whether it changed.
//
// Its checks go on, but make no status changes or alerts until
// LeaveMaintenance.
func EnterMaintenance(ctx context.Context, q *store.Queries, id int64, at time.Time, why string) (bool, error) {
	m, err := lock(ctx, q, id)
	if errors.Is(err, errNotFound) || (err == nil && (m.Paused || m.Status == StatusMaintenance)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := q.SetMonitorStatus(ctx, store.SetMonitorStatusParams{ID: id, Status: StatusMaintenance, Now: at}); err != nil {
		return false, err
	}
	return true, recordChange(ctx, q, id, m.Status, StatusMaintenance, at, why)
}

// LeaveMaintenance ends a monitor's maintenance, in q's transaction. Each
// location starts over from its newest result as if that were its first
// check: up when it was up; when it failed, down once the monitor's
// retries are used up (with none, at once), else pending until the checks
// after it use them up. The monitor's status follows from that as after
// any check, with an event and, when it is down, the alert. A monitor not
// in maintenance is left alone. It returns whether it changed.
func LeaveMaintenance(ctx context.Context, q *store.Queries, id int64, at time.Time) (bool, error) {
	m, err := lock(ctx, q, id)
	if errors.Is(err, errNotFound) || (err == nil && m.Status != StatusMaintenance) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rows, err := q.ListLatestLocationResults(ctx, id)
	if err != nil {
		return false, err
	}
	// The reason of a down alert is the message of a failed newest result.
	var reason string
	for _, row := range rows {
		next := state.Location{State: state.Pending}
		if row.ResultStatus != nil {
			next, _ = state.Next(next, int(m.Retries), check.Status(*row.ResultStatus))
			if next.State != state.Up && row.ResultMessage != nil && reason == "" {
				reason = *row.ResultMessage
			}
		}
		if err := setLocationState(ctx, q, id, row.Location, next); err != nil {
			return false, err
		}
	}
	return true, settle(ctx, q, m, at, reason, nil)
}
