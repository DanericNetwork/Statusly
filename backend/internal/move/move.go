// Package move holds move mode: the old master freezes before the final
// export to a new server, so nothing written after that export is lost.
//
// While the instance moves (instance.moving_since is set):
//   - API writes answer 503 with code "moving" (see Gate);
//   - the agent API answers 503 too, so agents keep their results in their
//     buffer and, after master_grace, send their alerts themselves;
//   - the check engine, housekeeping, maintenance windows and the outboxes
//     claim no work (they ask Paused);
//   - reads, such as public status pages, keep working.
//
// Once the new server runs, the admin announces its URL (Announce): the
// agent API then answers every agent with a message signed by the instance
// key that names the new URL, so agents follow by themselves.
//
// Cancelling the move resumes all of it. The state lives in Postgres, and
// every backend follows it through NOTIFY move_changed and a periodic
// re-read, so they all freeze and resume together.
package move

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/queue"
)

// Channel is the NOTIFY channel that announces a start or a cancel.
const Channel = "move_changed"

// Code is the error code of an answer refused because the instance moves.
const Code = "moving"

// refresh is how often every backend re-reads the state, in case it missed
// a NOTIFY.
const refresh = time.Minute

// ErrAlreadyMoving is returned by Start when a move is already under way.
var ErrAlreadyMoving = errors.New("the move has already started")

// ErrNotMoving is returned by Cancel when no move is under way.
var ErrNotMoving = errors.New("no move is under way")

// Mode is this backend's view of move mode.
type Mode struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	// since is the start of the move, nil when the instance doesn't move.
	since atomic.Pointer[time.Time]
	// movedTo is the new server's URL once a direct transfer finished, or
	// once the admin announced it.
	movedTo atomic.Pointer[string]
	// announced is when agents started being told about movedTo, nil
	// before.
	announced atomic.Pointer[time.Time]
	// follow checks a new server and tells agents about it; nil turns
	// announcing off.
	follow *Follow

	mu sync.Mutex
	// wake lists the NOTIFY channels of the workers to wake on a cancel,
	// so they claim their work at once instead of at their next idle tick.
	wake []string
}

// Load reads the current state. A nil logger means slog.Default().
func Load(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) (*Mode, error) {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Mode{pool: pool, log: logger.With("area", "move")}
	if err := m.reload(ctx); err != nil {
		return nil, err
	}
	if since, ok := m.Since(); ok {
		m.log.WarnContext(ctx, "this instance is in move mode: writes, checks and sending are paused", "moving_since", since)
	}
	return m, nil
}

// Since returns when the move started; ok is false when the instance
// doesn't move.
func (m *Mode) Since() (since time.Time, ok bool) {
	if p := m.since.Load(); p != nil {
		return *p, true
	}
	return time.Time{}, false
}

// MovedTo returns the new server's URL once a direct transfer to it
// finished, else "".
func (m *Mode) MovedTo() string {
	if p := m.movedTo.Load(); p != nil {
		return *p
	}
	return ""
}

// Announced returns the URL agents are told to follow, and since when; ok
// is false before the admin announced one.
func (m *Mode) Announced() (url string, since time.Time, ok bool) {
	p := m.announced.Load()
	if p == nil || !m.Moving() {
		return "", time.Time{}, false
	}
	return m.MovedTo(), *p, true
}

// Moving reports whether the instance moves. Workers pass it as their
// pause check.
func (m *Mode) Moving() bool {
	return m.since.Load() != nil
}

// WakeOnCancel adds NOTIFY channels to poke when a move is cancelled.
func (m *Mode) WakeOnCancel(channels ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wake = append(m.wake, channels...)
}

// Start freezes the instance. It returns when the move started.
func (m *Mode) Start(ctx context.Context) (time.Time, error) {
	var since time.Time
	err := m.change(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`UPDATE instance SET moving_since = now() WHERE moving_since IS NULL RETURNING moving_since`).Scan(&since)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyMoving
		}
		return err
	})
	if err != nil {
		return time.Time{}, err
	}
	since = since.UTC()
	m.since.Store(&since)
	return since, nil
}

// Cancel ends the move: writes, checks and sending resume on this server.
func (m *Mode) Cancel(ctx context.Context) error {
	err := m.change(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE instance SET moving_since = NULL, moved_to = NULL, announced_at = NULL WHERE moving_since IS NOT NULL`)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotMoving
		}
		return forgetTold(ctx, tx)
	})
	if err != nil {
		return err
	}
	m.resumed(ctx)
	return nil
}

// CancelSince ends the move only if it is the one that started at since,
// so a transfer that timed out never ends a move an admin started later.
// It returns ErrNotMoving when that move is no longer under way.
func (m *Mode) CancelSince(ctx context.Context, since time.Time) error {
	err := m.change(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE instance SET moving_since = NULL, moved_to = NULL, announced_at = NULL WHERE moving_since = $1`, since)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotMoving
		}
		return forgetTold(ctx, tx)
	})
	if err != nil {
		return err
	}
	m.resumed(ctx)
	return nil
}

// forgetTold forgets which agents were told about a move that ended.
func forgetTold(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `UPDATE agents SET moved_told_at = NULL WHERE moved_told_at IS NOT NULL`)
	return err
}

// MarkMoved records that the instance moved to url. Move mode stays on.
// Agents are not told until the admin announces it; a URL already
// announced stays.
func (m *Mode) MarkMoved(ctx context.Context, url string) error {
	var movedTo string
	err := m.change(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE instance SET moved_to = CASE WHEN announced_at IS NULL THEN $1 ELSE moved_to END
			WHERE moving_since IS NOT NULL RETURNING moved_to`, url).Scan(&movedTo)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMoving
		}
		return err
	})
	if err != nil {
		return err
	}
	m.movedTo.Store(&movedTo)
	return nil
}

// Announce starts telling agents that the instance moved to url. The
// caller checked that url is this instance. A new URL replaces the one
// announced before.
func (m *Mode) Announce(ctx context.Context, url string) (time.Time, error) {
	var at time.Time
	err := m.change(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE instance SET moved_to = $1, announced_at = now()
			WHERE moving_since IS NOT NULL RETURNING announced_at`, url).Scan(&at)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMoving
		}
		return err
	})
	if err != nil {
		return time.Time{}, err
	}
	at = at.UTC()
	m.movedTo.Store(&url)
	m.announced.Store(&at)
	return at, nil
}

// resumed clears the local state after a cancel and wakes the workers.
func (m *Mode) resumed(ctx context.Context) {
	m.since.Store(nil)
	m.movedTo.Store(nil)
	m.announced.Store(nil)
	// Only now: a worker woken before the state cleared would go back to
	// sleep. Other backends follow move_changed, else their next idle tick.
	m.mu.Lock()
	wake := append([]string(nil), m.wake...)
	m.mu.Unlock()
	for _, ch := range wake {
		if _, err := m.pool.Exec(ctx, `SELECT pg_notify($1, '')`, ch); err != nil {
			m.log.WarnContext(ctx, "can't wake a worker; it resumes at its next tick", "channel", ch, "error", err)
		}
	}
}

// change runs f and announces the change in one transaction.
func (m *Mode) change(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, m.pool, func(tx pgx.Tx) error {
		if err := f(tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT pg_notify($1, '')`, Channel); err != nil {
			return fmt.Errorf("announce the change: %w", err)
		}
		return nil
	})
}

// Run follows changes made by other backends until ctx ends.
func (m *Mode) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	var listening sync.WaitGroup
	listening.Go(func() { queue.Listen(ctx, m.pool, Channel, wake, m.log) })
	defer listening.Wait()

	t := time.NewTicker(refresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-t.C:
		}
		was := m.Moving()
		if err := m.reload(ctx); err != nil {
			if ctx.Err() == nil {
				m.log.WarnContext(ctx, "can't read the move state", "error", err)
			}
			continue
		}
		if now := m.Moving(); now != was {
			m.log.InfoContext(ctx, "move mode changed", "moving", now)
		}
	}
}

// reload reads the state from the database.
func (m *Mode) reload(ctx context.Context) error {
	var since, announced *time.Time
	var movedTo *string
	if err := m.pool.QueryRow(ctx, `SELECT moving_since, moved_to, announced_at FROM instance`).Scan(&since, &movedTo, &announced); err != nil {
		return fmt.Errorf("read the move state: %w", err)
	}
	for _, t := range []**time.Time{&since, &announced} {
		if *t != nil {
			utc := (*t).UTC()
			*t = &utc
		}
	}
	m.since.Store(since)
	m.movedTo.Store(movedTo)
	m.announced.Store(announced)
	return nil
}
