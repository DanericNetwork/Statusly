package maintenance

import (
	"context"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/maintenance/schedule"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// changedChannel wakes every backend's Run after a window write.
	changedChannel = "maintenance_changed"
	// retryDelay is the pause after applying the windows failed, for
	// example while Postgres is unreachable.
	retryDelay = 5 * time.Second
)

// Run applies the windows until ctx ends: at start, when a window or a
// monitor changes (NOTIFY maintenance_changed or monitors_changed), and
// when the next window starts or ends, queue.MaxIdle apart at most. Every
// backend runs it; a lock lets one at a time apply the windows.
func (s *Service) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	var listening sync.WaitGroup
	defer listening.Wait()
	for _, channel := range []string{changedChannel, monitor.ChangedChannel} {
		listening.Go(func() { queue.Listen(ctx, s.pool, channel, wake, s.log) })
	}
	for ctx.Err() == nil {
		wait := queue.MaxIdle
		var next time.Time
		var err error
		if s.paused == nil || !s.paused() {
			next, err = s.safeApply(ctx)
		}
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			s.log.ErrorContext(ctx, "applying maintenance windows failed; retrying", "error", err)
			wait = retryDelay
		case !next.IsZero():
			wait = min(max(next.Sub(s.now()), 0), queue.MaxIdle)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// safeApply is Apply with a panic turned into an error.
func (s *Service) safeApply(ctx context.Context) (next time.Time, err error) {
	defer func() {
		if p := recover(); p != nil {
			s.log.ErrorContext(ctx, "applying maintenance windows panicked", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return s.Apply(ctx)
}

// Apply brings the monitors in line with the windows in effect now, in one
// transaction: a covered monitor enters maintenance, one no longer covered
// leaves it, and a window that asks for it announces its start and end
// once. It returns when a window starts or ends next (zero for none), and
// does nothing while another backend applies them.
func (s *Service) Apply(ctx context.Context) (time.Time, error) {
	now := s.now()
	var next time.Time
	soonest := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	err := s.inTx(ctx, func(q *store.Queries) error {
		locked, err := q.TryMaintenanceLock(ctx)
		if err != nil || !locked {
			return err
		}
		rows, err := q.ListMaintenanceWindows(ctx)
		if err != nil {
			return err
		}
		titles := map[int64]string{}
		for _, row := range rows {
			occ, on := inEffect(row, now)
			if on {
				titles[row.ID] = row.Title
				soonest(occ.End)
			}
			if r, ok := ruleOf(row); ok && row.Enabled {
				if n, ok := r.Next(now); ok {
					soonest(n.Start)
				}
			}
			if err := track(ctx, q, row, occ, on, now); err != nil {
				return err
			}
		}

		// why holds each covered monitor with the title of the first
		// window that covers it, for its event.
		why := map[int64]string{}
		covered, err := q.ListCoveredMonitors(ctx, slices.Sorted(maps.Keys(titles)))
		if err != nil {
			return err
		}
		for _, c := range covered {
			if _, seen := why[c.MonitorID]; !seen {
				why[c.MonitorID] = titles[c.WindowID]
			}
		}
		inMaintenance, err := q.ListMonitorsInMaintenance(ctx)
		if err != nil {
			return err
		}
		for _, id := range inMaintenance {
			if _, stay := why[id]; stay {
				continue
			}
			if _, err := monitor.LeaveMaintenance(ctx, q, id, now); err != nil {
				return fmt.Errorf("monitor %d leaves maintenance: %w", id, err)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(why)) {
			if _, err := monitor.EnterMaintenance(ctx, q, id, now, why[id]); err != nil {
				return fmt.Errorf("monitor %d enters maintenance: %w", id, err)
			}
		}
		return nil
	})
	return next, err
}

// track records which occurrence of a window is in effect (occ, when on),
// and announces a start or an end that wasn't yet. A new occurrence right
// after another ends that one first.
func track(ctx context.Context, q *store.Queries, row store.MaintenanceWindow,
	occ schedule.Occurrence, on bool, now time.Time,
) error {
	running := row.RunningSince
	switch {
	case on && (running == nil || !running.Equal(occ.Start)):
		if running != nil {
			if err := announce(ctx, q, row, false, now); err != nil {
				return err
			}
		}
		if err := announce(ctx, q, row, true, now); err != nil {
			return err
		}
		start := occ.Start
		return q.SetMaintenanceRunning(ctx, store.SetMaintenanceRunningParams{ID: row.ID, RunningSince: &start})
	case !on && running != nil:
		if err := announce(ctx, q, row, false, now); err != nil {
			return err
		}
		return q.SetMaintenanceRunning(ctx, store.SetMaintenanceRunningParams{ID: row.ID})
	}
	return nil
}

// announce queues the start or the end of a window that asks for
// notifications, for the channels of the monitors it covers, in q's
// transaction.
func announce(ctx context.Context, q *store.Queries, row store.MaintenanceWindow, started bool, at time.Time) error {
	if !row.Notify {
		return nil
	}
	covered, err := q.ListCoveredMonitors(ctx, []int64{row.ID})
	if err != nil {
		return err
	}
	if len(covered) == 0 {
		return nil
	}
	ids := make([]int64, len(covered))
	for i, c := range covered {
		ids[i] = c.MonitorID
	}
	ev := notify.Event{Kind: notify.MaintenanceEnded, At: at, Maintenance: &notify.Maintenance{ID: row.ID, Title: row.Title}}
	if started {
		ev.Kind = notify.MaintenanceStarted
	}
	return notification.QueueChannelsEvent(ctx, q, ids, ev)
}
