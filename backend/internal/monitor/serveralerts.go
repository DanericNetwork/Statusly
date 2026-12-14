package monitor

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Server alerts: the master works a server monitor's result out again from
// each sample and the breaches it keeps in server_breaches
// (servercheck.Assess), so how long a breach has lasted survives a restart
// of the agent, and it queues the server alerts of the monitor's config: a
// breach whose action is notify once it has lasted its time and when it
// ends, and a restart of the server (server_boots). A monitor in
// maintenance tracks its breaches but sends no new alerts; the end of one
// that was sent still goes out.

// bootSlack is how much later a server's boot time (a sample's time minus
// its uptime) must be than the one before to count as a restart: the
// clocks and the uptime's whole seconds move it a little between samples.
const bootSlack = 2 * time.Minute

// assessServer applies the sample m, taken at r.at at location, to a
// server monitor's breaches and boot time, in q's transaction. It returns
// r with the status and message servercheck.Assess gives, and the server
// alerts to queue once the result is applied. A config that doesn't parse
// leaves r as the agent sent it, without alerts.
func (s *Service) assessServer(ctx context.Context, q *store.Queries, mon store.Monitor, location string, m servercheck.Metrics, r outcome) (outcome, []notify.Event, error) {
	cfg, err := servercheck.ParseConfig(mon.Config)
	if err != nil {
		s.log.WarnContext(ctx, "server monitor config doesn't parse; its result stands as sent", "monitor_id", mon.ID, "error", err)
		return r, nil, nil
	}
	quiet := mon.Status == StatusMaintenance
	about := &notify.Monitor{ID: mon.ID, Name: mon.Name}
	var events []notify.Event

	rows, err := q.ListServerBreaches(ctx, store.ListServerBreachesParams{MonitorID: mon.ID, Location: location})
	if err != nil {
		return r, nil, err
	}
	open := make(servercheck.Open, len(rows))
	alerted := make(map[servercheck.Key]*time.Time, len(rows))
	for _, row := range rows {
		k := servercheck.Key{Metric: row.Metric, Mount: row.Mount}
		open[k], alerted[k] = row.Since, row.AlertedAt
	}
	a := servercheck.Assess(cfg, m, r.at, open)
	r.status, r.message = a.Status, a.Message

	for _, b := range a.Breaches {
		k := b.Key()
		_, stored := open[k]
		at := alerted[k]
		if b.Action == servercheck.ActionNotify && b.Acting && at == nil && !quiet {
			at = &r.at
			events = append(events, notify.Event{
				Kind: notify.ServerAlert, At: r.at, Monitor: about, Breach: breachOf(b.Breach),
				BreachSeconds: seconds(r.at.Sub(b.Since)),
			})
		}
		if stored && at == alerted[k] {
			continue
		}
		err := q.UpsertServerBreach(ctx, store.UpsertServerBreachParams{
			MonitorID: mon.ID, Location: location, Metric: k.Metric, Mount: k.Mount, Since: b.Since, AlertedAt: at,
		})
		if err != nil {
			return r, nil, err
		}
	}
	for k, since := range a.Ended {
		if alerted[k] != nil {
			value, _ := m.Value(k)
			events = append(events, notify.Event{
				Kind: notify.ServerAlertResolved, At: r.at, Monitor: about,
				Breach:        &notify.Breach{Metric: k.Metric, Mount: k.Mount, Value: value, Threshold: cfg.Threshold(k)},
				BreachSeconds: seconds(r.at.Sub(since)),
			})
		}
		err := q.DeleteServerBreach(ctx, store.DeleteServerBreachParams{MonitorID: mon.ID, Location: location, Metric: k.Metric, Mount: k.Mount})
		if err != nil {
			return r, nil, err
		}
	}

	restarted, err := s.trackBoot(ctx, q, mon.ID, location, r.at, m.UptimeSeconds)
	if err != nil {
		return r, nil, err
	}
	if restarted && *cfg.NotifyReboot && !quiet {
		events = append(events, notify.Event{Kind: notify.ServerRebooted, At: r.at, Monitor: about, UptimeSeconds: m.UptimeSeconds})
	}
	return r, events, nil
}

// trackBoot stores when the server at a server monitor's location booted,
// as a sample taken at at with uptime tells, and reports whether that is a
// restart: later than the boot stored by more than bootSlack. The first
// sample, and one without an uptime, is none.
func (s *Service) trackBoot(ctx context.Context, q *store.Queries, monitorID int64, location string, at time.Time, uptime int64) (bool, error) {
	if uptime <= 0 {
		return false, nil
	}
	booted := at.Add(-time.Duration(uptime) * time.Second).Truncate(time.Second)
	prev, err := q.GetServerBoot(ctx, store.GetServerBootParams{MonitorID: monitorID, Location: location})
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if found && prev.Equal(booted) {
		return false, nil
	}
	if err := q.SetServerBoot(ctx, store.SetServerBootParams{MonitorID: monitorID, Location: location, BootedAt: booted}); err != nil {
		return false, err
	}
	return found && booted.Sub(prev) > bootSlack, nil
}

// queueServerAlerts queues a server monitor's server alerts for its
// channels, in q's transaction.
func queueServerAlerts(ctx context.Context, q *store.Queries, monitorID int64, events []notify.Event) error {
	for _, ev := range events {
		if err := notification.QueueMonitorEvent(ctx, q, monitorID, ev, nil); err != nil {
			return err
		}
	}
	return nil
}

func breachOf(b servercheck.Breach) *notify.Breach {
	return &notify.Breach{Metric: b.Metric, Mount: b.Mount, Value: b.Value, Threshold: b.Threshold}
}

// seconds is d in whole seconds.
func seconds(d time.Duration) int64 {
	return int64(d.Round(time.Second) / time.Second)
}
