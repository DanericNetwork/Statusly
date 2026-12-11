package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// WakeChannel is the NOTIFY channel that wakes the outbox worker.
	WakeChannel = "notifications"
	// SentByMaster is the sent_by of a notification this backend sent.
	// An agent that sends one itself records its own id.
	SentByMaster = "master"
	// MaxAttempts is how many times a notification is tried before it is
	// given up on.
	MaxAttempts = 10
	// sendTimeout bounds one send, whatever the channel type.
	sendTimeout = 30 * time.Second
	// lease is how long a claimed notification stays with its worker. It
	// outlasts sendTimeout and the worker's shutdown grace, so a
	// notification is never sent twice at once; after a crash it is
	// retried once the lease runs out.
	lease = 2 * time.Minute
	// retryBase and retryLimit bound the backoff between tries: 30 s,
	// doubling, at most an hour. The ten tries span about three hours.
	retryBase  = 30 * time.Second
	retryLimit = time.Hour
)

// QueueMonitorEvent queues ev for every enabled channel linked to a
// monitor. Pass the Queries of the transaction that changes the monitor's
// status, so the alerts go out if and only if the change commits.
func QueueMonitorEvent(ctx context.Context, q *store.Queries, monitorID int64, ev notify.Event) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	n, err := q.QueueMonitorNotifications(ctx, store.QueueMonitorNotificationsParams{
		MonitorID: monitorID, Event: string(ev.Kind), Payload: payload, Now: ev.At,
	})
	if err != nil {
		return fmt.Errorf("queue notifications: %w", err)
	}
	if n == 0 {
		return nil
	}
	return q.NotifyNotifications(ctx)
}

// permanentError is a send that can't succeed by trying again, such as one
// to a channel that was turned off. It is given up on at once.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(format string, args ...any) error {
	return &permanentError{err: fmt.Errorf(format, args...)}
}

// Worker returns the outbox worker. serve runs it until shutdown.
func (s *Service) Worker() *queue.Worker[store.ClaimNotificationRow] {
	return queue.NewWorker(s.pool, queue.Queue[store.ClaimNotificationRow]{
		Name:    "notifications",
		Channel: WakeChannel,
		Claim: func(ctx context.Context, now time.Time) (store.ClaimNotificationRow, bool, error) {
			row, err := s.q.ClaimNotification(ctx, store.ClaimNotificationParams{Now: now, LeaseUntil: now.Add(lease)})
			if errors.Is(err, pgx.ErrNoRows) {
				return row, false, nil
			}
			return row, err == nil, err
		},
		Run:  s.deliver,
		Done: s.sent,
		Fail: s.failed,
		NextRun: func(ctx context.Context) (time.Time, bool, error) {
			at, err := s.q.NextNotificationAttempt(ctx)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && at == nil) {
				return time.Time{}, false, nil
			}
			if err != nil {
				return time.Time{}, false, err
			}
			return *at, true, nil
		},
	}, s.log)
}

// deliver renders a claimed notification in the site's language, as the
// settings say now, and sends it to its channel.
func (s *Service) deliver(ctx context.Context, row store.ClaimNotificationRow) error {
	if !row.Enabled {
		return permanent("the channel is turned off")
	}
	n, ok := s.notifiers.Lookup(row.Type)
	if !ok {
		return permanent("unknown channel type %q", row.Type)
	}
	var ev notify.Event
	if err := json.Unmarshal(row.Payload, &ev); err != nil {
		return permanent("unreadable event: %w", err)
	}
	config, err := s.open(row.Type, row.Config)
	if err != nil {
		return permanent("the stored secret %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return n.Send(ctx, config, notify.Render(ev, s.site()))
}

// sent records a delivered notification.
func (s *Service) sent(ctx context.Context, row store.ClaimNotificationRow) error {
	by := SentByMaster
	if err := s.q.MarkNotificationSent(ctx, store.MarkNotificationSentParams{ID: row.ID, SentBy: &by, Now: s.now()}); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "notification sent", "notification_id", row.ID, "channel_id", row.ChannelID,
		"event", row.Event, "attempts", row.Attempts+1)
	return nil
}

// failed backs a notification off after a failed send, or gives up on it
// after MaxAttempts tries or a permanent failure.
func (s *Service) failed(ctx context.Context, row store.ClaimNotificationRow, sendErr error, now time.Time) error {
	attempts := int(row.Attempts) + 1
	msg := sendErr.Error()
	log := s.log.With("notification_id", row.ID, "channel_id", row.ChannelID, "event", row.Event, "attempts", attempts, "error", msg)
	params := store.RetryNotificationParams{ID: row.ID, LastError: &msg}
	if _, perm := errors.AsType[*permanentError](sendErr); perm || attempts >= MaxAttempts {
		log.ErrorContext(ctx, "giving up on a notification")
	} else {
		next := now.Add(queue.Backoff(attempts, retryBase, retryLimit))
		params.NextAttemptAt = &next
		log.WarnContext(ctx, "sending a notification failed; will retry", "retry_at", next)
	}
	return s.q.RetryNotification(ctx, params)
}

// Prune deletes the sent notifications, and those given up on, that are
// more than days old. A housekeeping job runs it.
func (s *Service) Prune(ctx context.Context, days int) error {
	n, err := s.q.PruneNotifications(ctx, s.now().AddDate(0, 0, -days))
	if err != nil {
		return err
	}
	if n > 0 {
		s.log.InfoContext(ctx, "pruned notifications", "rows", n)
	}
	return nil
}

// sendTest sends the test message to a channel with a plain config, at
// once, and returns the channel's error.
func (s *Service) sendTest(ctx context.Context, typ string, config json.RawMessage) error {
	n, ok := s.notifiers.Lookup(typ)
	if !ok {
		return fmt.Errorf("unknown channel type %q", typ)
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return n.Send(ctx, config, notify.Render(notify.Event{Kind: notify.Test, At: s.now()}, s.site()))
}
