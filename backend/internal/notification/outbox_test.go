package notification

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// worker returns the outbox worker on e's clock.
func (e *env) worker() *queue.Worker[store.ClaimNotificationRow] {
	w := e.s.Worker()
	w.SetClock(func() time.Time { return e.now })
	return w
}

func drain(t *testing.T, w *queue.Worker[store.ClaimNotificationRow]) {
	t.Helper()
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// addMonitor stores a monitor linked to channels.
func (e *env) addMonitor(name string, channels ...int64) int64 {
	e.t.Helper()
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `
		INSERT INTO monitors (name, type, config, interval_seconds, timeout_seconds, retries, status, status_since, created_at, updated_at)
		VALUES ($1, 'http', '{}', 60, 10, 0, 'up', $2, $2, $2) RETURNING id`, name, e.now).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, c := range channels {
		if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO monitor_channels (monitor_id, channel_id) VALUES ($1, $2)`, id, c); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

// queue queues ev for a monitor's channels, as a status change does.
func (e *env) queue(monitorID int64, ev notify.Event) {
	e.t.Helper()
	ctx := e.t.Context()
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		return QueueMonitorEvent(ctx, store.New(e.pool).WithTx(tx), monitorID, ev, nil)
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

type outboxRow struct {
	attempts      int32
	nextAttemptAt *time.Time
	sentAt        *time.Time
	sentBy        *string
	lastError     *string
}

// outbox returns the notifications of a channel, oldest first.
func (e *env) outbox(channelID int64) []outboxRow {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT attempts, next_attempt_at, sent_at, sent_by, last_error FROM notifications WHERE channel_id = $1 ORDER BY id`, channelID)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (outboxRow, error) {
		var r outboxRow
		err := row.Scan(&r.attempts, &r.nextAttemptAt, &r.sentAt, &r.sentBy, &r.lastError)
		return r, err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) only(channelID int64) outboxRow {
	e.t.Helper()
	rows := e.outbox(channelID)
	if len(rows) != 1 {
		e.t.Fatalf("%d notifications, want 1", len(rows))
	}
	return rows[0]
}

func TestOutboxRetries(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, func(n int) int {
		if n < 4 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	c := e.create(webhookChannel("Ops", h.srv.URL))
	m := e.addMonitor("API", c.ID)
	start := e.now
	e.queue(m, notify.Event{Kind: notify.MonitorDown, At: start, Monitor: &notify.Monitor{ID: m, Name: "API"}, Reason: "status 500"})
	w := e.worker()

	// Tries at start, then after 30 s, 60 s and 120 s more.
	for i, at := range []time.Duration{0, 30 * time.Second, 90 * time.Second, 210 * time.Second} {
		if at > 0 {
			e.now = start.Add(at - time.Second)
			drain(t, w)
			if n := len(h.requests()); n != i {
				t.Fatalf("%d requests a second before try %d, want %d", n, i+1, i)
			}
		}
		e.now = start.Add(at)
		drain(t, w)
		if n := len(h.requests()); n != i+1 {
			t.Fatalf("%d requests at try %d", n, i+1)
		}
	}

	r := e.only(c.ID)
	if r.attempts != 4 || r.nextAttemptAt != nil || r.sentAt == nil || !r.sentAt.Equal(e.now) ||
		r.sentBy == nil || *r.sentBy != SentByMaster {
		t.Errorf("after sending %+v", r)
	}
	if r.lastError == nil || *r.lastError != "status 503: failure 3" {
		t.Errorf("last_error %v, want the third failure", r.lastError)
	}
	p := h.requests()[3].payload
	if p["event"] != "monitor_down" || p["status"] != "down" || p["reason"] != "status 500" ||
		p["message"] != "API is down: status 500" || p["url"] != testPublicURL+"monitors/"+strconv.FormatInt(m, 10) {
		t.Errorf("payload %v", p)
	}

	e.now = e.now.Add(24 * time.Hour)
	drain(t, w)
	if n := len(h.requests()); n != 4 {
		t.Errorf("%d requests after sending, want 4", n)
	}
}

// A send that says when to try again is retried no sooner, up to the
// backoff's limit; a shorter wait keeps the backoff.
func TestOutboxRetryAfter(t *testing.T) {
	tests := []struct {
		name string
		wait time.Duration
		want time.Duration
	}{
		{name: "longer than the backoff", wait: 10 * time.Minute, want: 10 * time.Minute},
		{name: "shorter than the backoff", wait: time.Second, want: retryBase},
		{name: "past the limit", wait: 5 * time.Hour, want: retryLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.signIn()
			e.rateLimit = tt.wait
			c := e.create(map[string]any{"name": "Limited", "type": rateLimitedType, "config": map[string]any{}})
			m := e.addMonitor("API", c.ID)
			e.queue(m, notify.Event{Kind: notify.MonitorDown, At: e.now, Monitor: &notify.Monitor{ID: m, Name: "API"}})
			drain(t, e.worker())
			r := e.only(c.ID)
			if r.attempts != 1 || r.nextAttemptAt == nil || !r.nextAttemptAt.Equal(e.now.Add(tt.want)) {
				t.Errorf("after a rate-limited try %+v, want the next at +%v", r, tt.want)
			}
		})
	}
}

func TestOutboxGivesUp(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, failing)
	c := e.create(webhookChannel("Ops", h.srv.URL))
	m := e.addMonitor("API", c.ID)
	e.queue(m, notify.Event{Kind: notify.MonitorUp, At: e.now, Monitor: &notify.Monitor{ID: m, Name: "API"}, DowntimeSeconds: 60})
	w := e.worker()

	waits := []time.Duration{30, 60, 120, 240, 480, 960, 1920, 3600, 3600}
	for i := 1; i <= MaxAttempts; i++ {
		before := e.now
		drain(t, w)
		if n := len(h.requests()); n != i {
			t.Fatalf("%d requests at try %d", n, i)
		}
		r := e.only(c.ID)
		if r.attempts != int32(i) || r.sentAt != nil {
			t.Fatalf("after try %d: %+v", i, r)
		}
		if i == MaxAttempts {
			if r.nextAttemptAt != nil {
				t.Fatalf("next_attempt_at %v after the last try, want none", r.nextAttemptAt)
			}
			break
		}
		if r.nextAttemptAt == nil || !r.nextAttemptAt.Equal(before.Add(waits[i-1]*time.Second)) {
			t.Fatalf("after try %d next_attempt_at %v, want %v later", i, r.nextAttemptAt, waits[i-1]*time.Second)
		}
		e.now = *r.nextAttemptAt
	}

	e.now = e.now.Add(48 * time.Hour)
	drain(t, w)
	if n := len(h.requests()); n != MaxAttempts {
		t.Errorf("%d requests after giving up, want %d", n, MaxAttempts)
	}
	if r := e.only(c.ID); r.lastError == nil || *r.lastError != "status 500: failure 10" {
		t.Errorf("last_error %v", r.lastError)
	}
}

func TestOutboxDisabledChannel(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, nil)
	on := e.create(webhookChannel("On", h.srv.URL))
	off := e.create(map[string]any{"name": "Off", "type": "webhook", "config": map[string]any{"url": h.srv.URL}, "enabled": false})
	m := e.addMonitor("API", on.ID, off.ID)
	unlinked := e.create(webhookChannel("Unlinked", h.srv.URL))

	e.queue(m, notify.Event{Kind: notify.MonitorDown, At: e.now, Monitor: &notify.Monitor{ID: m, Name: "API"}})
	if n := len(e.outbox(off.ID)); n != 0 {
		t.Errorf("%d notifications for the turned-off channel, want 0", n)
	}
	if n := len(e.outbox(unlinked.ID)); n != 0 {
		t.Errorf("%d notifications for the unlinked channel, want 0", n)
	}
	if n := len(e.outbox(on.ID)); n != 1 {
		t.Errorf("%d notifications for the linked channel, want 1", n)
	}
}

func TestOutboxChannelTurnedOff(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, nil)
	c := e.create(webhookChannel("Ops", h.srv.URL))
	m := e.addMonitor("API", c.ID)
	e.queue(m, notify.Event{Kind: notify.MonitorDown, At: e.now, Monitor: &notify.Monitor{ID: m, Name: "API"}})
	want(t, e.do(http.MethodPatch, channelPath(c.ID, ""), map[string]any{"enabled": false}), http.StatusOK)

	drain(t, e.worker())
	if n := len(h.requests()); n != 0 {
		t.Errorf("%d requests to a turned-off channel", n)
	}
	r := e.only(c.ID)
	if r.attempts != 1 || r.nextAttemptAt != nil || r.sentAt != nil || r.lastError == nil {
		t.Errorf("after the try %+v, want it given up on", r)
	}
}

// Each send ends with a notification_result for the browsers: retrying
// after a failure, then sent.
func TestOutboxPublishesResults(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t, func(n int) int {
		if n == 1 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	c := e.create(webhookChannel("Ops", h.srv.URL))
	m := e.addMonitor("API", c.ID)

	conn, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "LISTEN notification_result"); err != nil {
		t.Fatal(err)
	}
	next := func() ResultEvent {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ev ResultEvent
		if err := json.Unmarshal([]byte(n.Payload), &ev); err != nil {
			t.Fatalf("payload %s: %v", n.Payload, err)
		}
		return ev
	}

	e.queue(m, notify.Event{Kind: notify.MonitorDown, At: e.now, Monitor: &notify.Monitor{ID: m, Name: "API"}})
	w := e.worker()
	drain(t, w)
	if ev := next(); ev.Status != StatusRetrying || ev.MonitorID == nil || *ev.MonitorID != m || ev.ChannelID != c.ID {
		t.Errorf("after the failed try %+v, want retrying for monitor %d", ev, m)
	}
	e.now = e.now.Add(time.Hour)
	drain(t, w)
	if ev := next(); ev.Status != StatusSent || ev.MonitorID == nil || *ev.MonitorID != m {
		t.Errorf("after the second try %+v, want sent", ev)
	}
}

func TestPrune(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	c := e.create(webhookChannel("Ops", "https://hooks.example.com"))
	old := e.now.AddDate(0, 0, -31)
	recent := e.now.AddDate(0, 0, -29)
	add := func(created time.Time, state string) int64 {
		t.Helper()
		var next, sent, by any // all null: given up on
		switch state {
		case "sent":
			sent, by = created, SentByMaster
		case "pending":
			next = e.now
		}
		var id int64
		err := e.pool.QueryRow(t.Context(), `
			INSERT INTO notifications (channel_id, event, payload, attempts, next_attempt_at, sent_at, sent_by, created_at)
			VALUES ($1, 'monitor_down', '{}', 1, $2, $3, $4, $5) RETURNING id`, c.ID, next, sent, by, created).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add(old, "sent")
	add(old, "given up")
	keep := map[int64]bool{
		add(old, "pending"):     true,
		add(recent, "sent"):     true,
		add(recent, "given up"): true,
		add(e.now, "pending"):   true,
		add(e.now, "sent"):      true,
	}

	if err := e.s.Prune(t.Context(), 30); err != nil {
		t.Fatal(err)
	}
	rows, err := e.pool.Query(t.Context(), `SELECT id FROM notifications`)
	if err != nil {
		t.Fatal(err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != len(keep) {
		t.Errorf("%d notifications left, want %d", len(left), len(keep))
	}
	for _, id := range left {
		if !keep[id] {
			t.Errorf("notification %d was kept", id)
		}
	}
}
