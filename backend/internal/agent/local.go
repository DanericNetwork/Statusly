package agent

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance/schedule"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
)

// Local alerts: when an admin lets this agent alert itself, its config
// carries the channels to alert through, with their secrets. Once the
// master hasn't answered for the grace period, the agent sends "master
// unreachable" to every one of them, then the down and up alerts of its own
// monitors (to the channels each monitor uses), and "master reachable" when
// the master answers again. A result whose alert it sent carries
// notified_locally, so the master doesn't send that alert again.

// DefaultMasterGrace is how long the master may be unreachable before the
// agent alerts itself.
const DefaultMasterGrace = 2 * time.Minute

// Retries of a local alert: from localRetryBase, doubling up to
// localRetryLimit, at most localAttempts tries (about half an hour).
const (
	localRetryBase  = 15 * time.Second
	localRetryLimit = 5 * time.Minute
	localAttempts   = 10
	// localSendTimeout bounds one try, like the master's outbox.
	localSendTimeout = 30 * time.Second
	// maxQueued bounds the alerts waiting for one channel.
	maxQueued = 100
)

// localAlertsKeyInfo is the HKDF info of the key that seals the kept local
// alerts.
const localAlertsKeyInfo = "statusly-agent local alerts v1"

// localAlertsKey derives the key that seals the kept local alerts from the
// credential, with HKDF-SHA256. The buffer alone then doesn't give away the
// channels' secrets, and enrolling again (a new credential) leaves the old
// ones unreadable.
func localAlertsKey(c credential) []byte {
	key, err := hkdf.Key(sha256.New, []byte(c.Credential), nil, localAlertsKeyInfo, buffer.KeySize)
	if err != nil {
		panic(err) // only for a key longer than HKDF-SHA256 can make
	}
	return key
}

// localConfig is the local alerts of the config in use, ready to send.
type localConfig struct {
	agent    agentapi.Agent
	site     notify.Site
	channels []localChannel
}

// localChannel is a channel with the notifier that sends to it.
type localChannel struct {
	id       int64
	name     string
	typ      string
	config   json.RawMessage
	notifier notify.Notifier
	monitors map[int64]bool
}

// buildLocal readies a config's local alerts, or returns nil when there
// are none. A channel of a type this agent can't send is left out with a
// warning.
func buildLocal(la *agentapi.LocalAlerts, types *notify.Registry, version string, log *slog.Logger) *localConfig {
	if la == nil || len(la.Channels) == 0 {
		return nil
	}
	site := la.Site
	out := &localConfig{
		agent: la.Agent,
		site:  notify.Site{Name: site.Name, Language: site.Language, PublicURL: site.PublicURL},
	}
	for _, c := range la.Channels {
		var n notify.Notifier
		switch c.Type {
		case email.Type:
			s := smtpmail.Settings{SiteName: site.Name, PublicURL: site.PublicURL, Language: site.Language}
			if la.SMTP != nil {
				s.Host, s.Port, s.Username, s.Password = la.SMTP.Host, la.SMTP.Port, la.SMTP.Username, la.SMTP.Password
				s.From, s.Security = la.SMTP.From, la.SMTP.Security
			}
			n = email.New(s, func() string { return site.TimeZone })
		case webpush.Type:
			var keys agentapi.WebPush
			if la.WebPush != nil {
				keys = *la.WebPush
			}
			subs := make(fixedSubscriptions, len(c.Subscriptions))
			for i, s := range c.Subscriptions {
				subs[i] = webpush.Subscription{ID: s.ID, Endpoint: s.Endpoint, P256dh: s.P256dh, Auth: s.Auth}
			}
			n = webpush.New(subs, webpush.Options{
				Version:    version,
				PrivateKey: func() string { return keys.PrivateKey },
				Subject:    func() string { return keys.Subject },
				SiteName:   func() string { return site.Name },
				Logger:     log,
			})
		default:
			var ok bool
			if n, ok = types.Lookup(c.Type); !ok {
				log.Warn("this agent can't send alerts of this channel type; update the agent", "channel_id", c.ID, "type", c.Type)
				continue
			}
		}
		monitors := make(map[int64]bool, len(c.MonitorIDs))
		for _, id := range c.MonitorIDs {
			monitors[id] = true
		}
		out.channels = append(out.channels, localChannel{
			id: c.ID, name: c.Name, typ: c.Type, config: c.Config, notifier: n, monitors: monitors,
		})
	}
	if len(out.channels) == 0 {
		return nil
	}
	return out
}

// forMonitor reports whether any channel takes the alerts of a monitor.
func (l *localConfig) forMonitor(id int64) bool {
	for _, c := range l.channels {
		if c.monitors[id] {
			return true
		}
	}
	return false
}

// fixedSubscriptions are the devices of a webpush channel as the master
// sent them. An expired one stays: the master deletes it at its next send.
type fixedSubscriptions []webpush.Subscription

func (f fixedSubscriptions) Subscriptions(context.Context, []int64) ([]webpush.Subscription, error) {
	return f, nil
}

func (fixedSubscriptions) Expire(context.Context, int64) error { return nil }

// monitorEvent returns the alert of a monitor's change of state, if it is
// one: down (from up or pending) with the reason, and up again after being
// down with how long that lasted, as the master sends them. downSince is
// when the monitor went down. The agent knows only its own location's
// state, so for a monitor that runs from more locations the alert names
// agent as the only place it was seen from.
func monitorEvent(m agentapi.Monitor, agent string, from, to state.State, at time.Time, reason string, downSince time.Time) (notify.Event, bool) {
	ev := notify.Event{At: at, Monitor: &notify.Monitor{ID: m.ID, Name: m.Name}}
	if m.Locations > 1 {
		ev.SeenFrom = agent
	}
	switch {
	case to == state.Down:
		ev.Kind, ev.Reason = notify.MonitorDown, reason
	case to == state.Up && from == state.Down:
		ev.Kind = notify.MonitorUp
		if !downSince.IsZero() {
			ev.DowntimeSeconds = int64(at.Sub(downSince).Round(time.Second) / time.Second)
		}
	default:
		return notify.Event{}, false
	}
	return ev, true
}

// window is a maintenance window as the agent applies it.
type window struct {
	rule     schedule.Rule
	ended    *time.Time
	monitors map[int64]bool
}

// wallLayout is how the master sends a window's start.
const wallLayout = "2006-01-02T15:04:05"

// parseWindows reads a config's maintenance windows. A window that doesn't
// parse (an unknown time zone on this server) is left out with a warning.
func parseWindows(ws []agentapi.MaintenanceWindow, log *slog.Logger) []window {
	out := make([]window, 0, len(ws))
	for _, w := range ws {
		loc, err := time.LoadLocation(w.TimeZone)
		if err != nil {
			log.Warn("left out a maintenance window: unknown time zone", "window_id", w.ID, "time_zone", w.TimeZone, "error", err)
			continue
		}
		start, err := time.Parse(wallLayout, w.StartsAt)
		if err != nil {
			log.Warn("left out a maintenance window: unreadable start", "window_id", w.ID, "starts_at", w.StartsAt, "error", err)
			continue
		}
		r := schedule.Rule{
			Recurrence: schedule.Recurrence(w.Recurrence),
			Start:      start,
			Duration:   time.Duration(w.DurationMinutes) * time.Minute,
			DayOfMonth: int(w.DayOfMonth),
			Location:   loc,
		}
		for _, d := range w.Weekdays {
			r.Weekdays = append(r.Weekdays, time.Weekday(d))
		}
		monitors := make(map[int64]bool, len(w.MonitorIDs))
		for _, id := range w.MonitorIDs {
			monitors[id] = true
		}
		out = append(out, window{rule: r, ended: w.EndedOccurrence, monitors: monitors})
	}
	return out
}

// inMaintenance reports whether a window covers a monitor at t, as the
// master works it out: an occurrence ended early no longer counts.
func inMaintenance(windows []window, monitorID int64, t time.Time) bool {
	for _, w := range windows {
		if !w.monitors[monitorID] {
			continue
		}
		occ, ok := w.rule.At(t)
		if ok && (w.ended == nil || !occ.Start.Equal(*w.ended)) {
			return true
		}
	}
	return false
}

// delivery is one alert for one channel.
type delivery struct {
	channel localChannel
	msg     notify.Message
}

// outbox sends local alerts in the background: each channel's in order,
// each retried with a growing backoff, so a channel that is down too
// doesn't hold up the others. It lives in memory: alerts still waiting
// when the agent stops are lost.
type outbox struct {
	ctx context.Context
	log *slog.Logger

	mu      sync.Mutex
	queues  map[int64][]delivery
	running sync.WaitGroup
	// sleep waits between tries; tests shorten it.
	sleep func(ctx context.Context, d time.Duration)
}

func newOutbox(ctx context.Context, log *slog.Logger) *outbox {
	return &outbox{ctx: ctx, log: log, queues: map[int64][]delivery{}, sleep: sleep}
}

// add queues an alert for its channel. The first in a channel's queue is
// the one being sent; past maxQueued the oldest after it is dropped.
func (o *outbox) add(d delivery) {
	o.mu.Lock()
	defer o.mu.Unlock()
	q, busy := o.queues[d.channel.id]
	if len(q) >= maxQueued {
		o.log.Warn("too many local alerts wait for a channel; dropped the oldest", "channel_id", d.channel.id)
		q = append(q[:1], q[2:]...)
	}
	o.queues[d.channel.id] = append(q, d)
	if !busy {
		o.running.Go(func() { o.drain(d.channel.id) })
	}
}

// drain sends a channel's alerts until none is left.
func (o *outbox) drain(channelID int64) {
	for {
		o.mu.Lock()
		q := o.queues[channelID]
		if len(q) == 0 || o.ctx.Err() != nil {
			delete(o.queues, channelID)
			o.mu.Unlock()
			return
		}
		d := q[0]
		o.mu.Unlock()

		o.deliver(d)

		o.mu.Lock()
		o.queues[channelID] = o.queues[channelID][1:]
		o.mu.Unlock()
	}
}

// deliver tries an alert until it is sent, it fails localAttempts times,
// or the agent stops.
func (o *outbox) deliver(d delivery) {
	log := o.log.With("channel_id", d.channel.id, "channel", d.channel.name, "event", d.msg.Event)
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(o.ctx, localSendTimeout)
		err := d.channel.notifier.Send(ctx, d.channel.config, d.msg)
		cancel()
		if err == nil {
			log.Info("local alert sent", "attempts", attempt)
			return
		}
		if o.ctx.Err() != nil {
			log.Warn("the agent stopped before a local alert was sent", "error", err)
			return
		}
		if attempt >= localAttempts {
			log.Error("giving up on a local alert", "attempts", attempt, "error", err)
			return
		}
		wait := min(localRetryBase<<(attempt-1), localRetryLimit)
		if ra, ok := errors.AsType[*notify.RetryAfterError](err); ok {
			wait = min(max(wait, ra.After), localRetryLimit)
		}
		log.Warn("sending a local alert failed; will retry", "attempts", attempt, "retry_in", wait.String(), "error", err)
		o.sleep(o.ctx, wait)
	}
}

// wait waits for the sends under way to stop; ctx must have ended.
func (o *outbox) wait() { o.running.Wait() }
