package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
)

// hook is a webhook endpoint that keeps the bodies it gets.
type hook struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
}

func newHook(t *testing.T) *hook {
	h := &hook{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("webhook body %s: %v", raw, err)
		}
		h.mu.Lock()
		h.bodies = append(h.bodies, body)
		h.mu.Unlock()
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hook) received() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.bodies)
}

// channel stores a webhook channel to url and returns its id.
func (e *env) channel(name, url string, isDefault, enabled bool) int64 {
	e.t.Helper()
	config, _ := json.Marshal(map[string]string{"url": url})
	var id int64
	err := e.pool.QueryRow(e.t.Context(), `
		INSERT INTO notification_channels (name, type, config, is_default, enabled, created_at, updated_at)
		VALUES ($1, 'webhook', $2, $3, $4, $5, $5) RETURNING id`,
		name, config, isDefault, enabled, e.now).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// sendAlerts runs the notification outbox once with e's clock.
func (e *env) sendAlerts() {
	e.t.Helper()
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New("test"))
	n := notification.New(e.pool, notifiers, e.s.box, notification.Config{
		SiteName:  func() string { return "Statusly" },
		Language:  func() string { return "en" },
		PublicURL: func() string { return testPublicURL },
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	w := n.Worker()
	w.SetClock(func() time.Time { return e.now })
	if err := w.Drain(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// A monitor going down sends one webhook, staying down sends nothing more,
// and coming back up sends one with the downtime. The first success of a
// new monitor is no news.
func TestAlertsOnDownAndUp(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t)
	off := newHook(t)
	ch := e.channel("Hook", h.srv.URL, false, true)
	e.channel("Off", off.srv.URL, false, false)
	m := e.monitorWith("api", map[string]any{"channel_ids": []int64{ch}})

	up := func(context.Context, string) check.Result { return check.Result{Status: check.Up} }
	down := func(context.Context, string) check.Result {
		return check.Result{Status: check.Down, Message: "connection refused"}
	}
	steps := []struct {
		answer func(context.Context, string) check.Result
		after  time.Duration // since the previous step
		sent   int           // webhooks so far
	}{
		{up, 0, 0}, // pending to up
		{down, time.Minute, 1},
		{down, time.Minute, 1},
		{up, 4 * time.Minute, 2},
		{up, time.Minute, 2},
	}
	for i, st := range steps {
		e.now = e.now.Add(st.after)
		e.checker.answer = st.answer
		e.drain()
		e.sendAlerts()
		if got := len(h.received()); got != st.sent {
			t.Fatalf("step %d: %d webhooks, want %d", i+1, got, st.sent)
		}
	}
	if got := off.received(); len(got) != 0 {
		t.Errorf("an unlinked channel got %v", got)
	}

	bodies := h.received()
	monitorJSON := map[string]any{"id": float64(m.ID), "name": "api"}
	link := fmt.Sprintf("https://status.example.com/monitors/%d", m.ID)
	checks := []struct {
		field string
		got   any
		want  any
	}{
		{"down event", bodies[0]["event"], "monitor_down"},
		{"down status", bodies[0]["status"], "down"},
		{"down reason", bodies[0]["reason"], "connection refused"},
		{"down message", bodies[0]["message"], "api is down: connection refused"},
		{"down monitor", fmt.Sprint(bodies[0]["monitor"]), fmt.Sprint(monitorJSON)},
		{"down url", bodies[0]["url"], link},
		{"down time", bodies[0]["time"], e.now.Add(-6 * time.Minute).Format(time.RFC3339)},
		{"up event", bodies[1]["event"], "monitor_up"},
		{"up status", bodies[1]["status"], "up"},
		{"up downtime", bodies[1]["downtime_seconds"], float64(5 * 60)},
		{"up message", bodies[1]["message"], "api is up again. It was down for 5 minutes."},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.field, c.got, c.want)
		}
	}
}

// The monitor page's delivery log: each notification of the monitor's
// events with its channel and how its sends went, newest first.
func TestMonitorNotifications(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	h := newHook(t)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(broken.Close)
	ok := e.channel("Hook", h.srv.URL, false, true)
	bad := e.channel("Broken", broken.URL, false, true)
	m := e.monitorWith("api", map[string]any{"channel_ids": []int64{ok, bad}})
	other := e.monitorWith("other", map[string]any{"channel_ids": []int64{ok}})

	e.checker.answer = func(context.Context, string) check.Result {
		return check.Result{Status: check.Down, Message: "connection refused"}
	}
	e.drain()
	e.sendAlerts()

	type page struct {
		Notifications []Delivery `json:"notifications"`
		Next          *string    `json:"next"`
	}
	got := e.do(http.MethodGet, path(m, "/notifications"), nil)
	want(t, got, http.StatusOK)
	p := decodeAs[page](t, got)
	if len(p.Notifications) != 2 || p.Next != nil {
		t.Fatalf("notifications %+v, want 2 on one page", p)
	}
	byChannel := map[int64]Delivery{}
	for _, d := range p.Notifications {
		byChannel[d.Channel.ID] = d
	}
	if d := byChannel[ok]; d.Event != "monitor_down" || d.Status != notification.StatusSent || d.Attempts != 1 ||
		d.SentAt == nil || d.LastError != nil || d.Channel.Name != "Hook" || d.Channel.Type != "webhook" {
		t.Errorf("sent notification %+v", d)
	}
	if d := byChannel[bad]; d.Status != notification.StatusRetrying || d.Attempts != 1 || d.SentAt != nil ||
		d.NextAttemptAt == nil || d.LastError == nil || *d.LastError != "status 502" {
		t.Errorf("failed notification %+v, want retrying with the error", d)
	}

	got = e.do(http.MethodGet, path(other, "/notifications?limit=1"), nil)
	want(t, got, http.StatusOK)
	if p := decodeAs[page](t, got); len(p.Notifications) != 1 || p.Notifications[0].Channel.ID != ok || p.Next != nil {
		t.Errorf("other monitor's notifications %+v, want its own one", p)
	}

	want(t, e.do(http.MethodGet, fmt.Sprintf("/api/monitors/%d/notifications", other.ID+100), nil), http.StatusNotFound)
}

// A new monitor without channel_ids gets the default channels; channel_ids
// replaces the links and must name channels that exist.
func TestMonitorChannels(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	def := e.channel("Default", "https://hooks.example.com/a", true, true)
	other := e.channel("Other", "https://hooks.example.com/b", false, true)

	ids := func(m Monitor) string { return fmt.Sprint(m.ChannelIDs) }
	m := e.create(validMonitor())
	if ids(m) != fmt.Sprint([]int64{def}) {
		t.Errorf("new monitor channels %v, want the default %d", m.ChannelIDs, def)
	}
	none := validMonitor()
	none["channel_ids"] = []int64{}
	if got := e.create(none); len(got.ChannelIDs) != 0 {
		t.Errorf("monitor created with no channels has %v", got.ChannelIDs)
	}

	got := e.do(http.MethodPatch, path(m, ""), map[string]any{"channel_ids": []int64{other, other}})
	want(t, got, http.StatusOK)
	if m = monitorOf(t, got); ids(m) != fmt.Sprint([]int64{other}) {
		t.Errorf("channels after PATCH %v, want [%d]", m.ChannelIDs, other)
	}
	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"name": "Renamed"})
	want(t, got, http.StatusOK)
	if m = monitorOf(t, got); ids(m) != fmt.Sprint([]int64{other}) {
		t.Errorf("a PATCH without channel_ids changed them to %v", m.ChannelIDs)
	}

	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"channel_ids": []int64{other, 999999}})
	want(t, got, http.StatusUnprocessableEntity)
	if fields, _ := got.body["fields"].(map[string]any); fields["channel_ids"] == nil {
		t.Errorf("unknown channel: body %v", got.body)
	}
	bad := validMonitor()
	bad["channel_ids"] = []int64{999999}
	want(t, e.do(http.MethodPost, "/api/monitors", bad), http.StatusUnprocessableEntity)

	if _, err := e.pool.Exec(t.Context(), `DELETE FROM notification_channels WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	got = e.do(http.MethodGet, "/api/monitors", nil)
	want(t, got, http.StatusOK)
	list, _ := got.body["monitors"].([]any)
	for _, item := range list {
		if mon, _ := item.(map[string]any); mon["id"] == float64(m.ID) && fmt.Sprint(mon["channel_ids"]) != "[]" {
			t.Errorf("deleted channel still linked: %v", mon["channel_ids"])
		}
	}
}
