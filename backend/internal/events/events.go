// Package events pushes live updates to the browser over Server-Sent Events
// (GET /api/events).
//
// One Hub per backend holds a single Postgres connection that LISTENs on the
// channels below and fans every notification out to the open streams.
// Postgres delivers a notification only when its transaction commits, so a
// rolled-back change never reaches a browser, and every backend hears the
// changes made by the others.
//
// A stream carries no history. A browser reads the current state when its
// stream opens and applies the events after that. When the hub loses its
// listener it ends every stream, since they missed whatever was sent in the
// meantime; the browsers reconnect and read the state again.
//
// Other packages can take the notifications themselves with Subscribe, to
// serve streams of their own: a display's stream (internal/display) has no
// session, so it filters and reshapes what it passes on. Such a subscriber
// may have the hub listen on more channels (AlsoListen), which the session
// streams don't carry.
package events

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// channels are the NOTIFY channels a stream carries. In the stream, the
// event name is the channel and the data is its payload, a JSON object.
// internal/agents sends agent_state when an agent goes offline or online.
var channels = []string{"check_result", "monitor_state", "notification_result", "agent_state"}

const (
	// keepAlive is how often a stream gets a comment line, so Caddy, a
	// Cloudflare tunnel (which drops a connection that is silent for 100 s)
	// and the browser keep an idle stream open.
	keepAlive = 25 * time.Second
	// backlog is how many events a stream may fall behind. A stream further
	// behind is ended rather than holding up the others; its browser
	// reconnects and reads the current state.
	backlog = 64
	// retryDelay is the pause before listening again after the listener
	// failed, for example while Postgres restarts.
	retryDelay = 5 * time.Second
)

// Hub fans the notifications of one LISTEN connection out to every open
// stream on this backend.
type Hub struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	// keepAlive and retryDelay are the constants above; tests shorten them.
	keepAlive  time.Duration
	retryDelay time.Duration

	mu sync.Mutex
	// listening is true while the listener runs. Streams open only then,
	// so none of them misses an event without being told.
	listening bool
	// streams holds a channel per open stream. Each event is sent as the
	// bytes to write, formatted once for all streams.
	streams map[chan []byte]struct{}
	// subs holds a channel per Subscribe subscription.
	subs map[chan Notification]struct{}
	// extra are the channels only subscriptions get (AlsoListen).
	extra []string
}

// Notification is a NOTIFY as a subscription receives it.
type Notification struct {
	Channel string
	Payload string
}

// New returns a hub that listens through pool. Start it with Run. A nil
// logger means slog.Default().
func New(pool *pgxpool.Pool, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{
		pool:       pool,
		log:        logger.With("worker", "events"),
		keepAlive:  keepAlive,
		retryDelay: retryDelay,
		streams:    map[chan []byte]struct{}{},
		subs:       map[chan Notification]struct{}{},
	}
}

// AlsoListen has the hub listen on more channels, for subscriptions only:
// the session streams never carry them. Call it before Run; a listener
// that is running takes them up when it next starts.
func (h *Hub) AlsoListen(names ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, n := range names {
		if !slices.Contains(channels, n) && !slices.Contains(h.extra, n) {
			h.extra = append(h.extra, n)
		}
	}
}

// listened returns every channel the listener listens on.
func (h *Hub) listened() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append(slices.Clone(channels), h.extra...)
}

// Run listens until ctx ends. When the listener fails, it ends every open
// stream and listens again after a pause. When ctx ends, it ends every
// open stream too.
func (h *Hub) Run(ctx context.Context) {
	for {
		err := h.listen(ctx)
		h.stop()
		if ctx.Err() != nil {
			return
		}
		h.log.WarnContext(ctx, "event listener stopped; retrying", "error", err)
		t := time.NewTimer(h.retryDelay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (h *Hub) listen(ctx context.Context) error {
	conn, err := h.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		// Back in the pool, the connection must not keep collecting
		// notifications. A broken one fails here and the pool drops it.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, "UNLISTEN *"); err != nil {
			_ = conn.Conn().Close(uctx)
		}
		conn.Release()
	}()
	for _, c := range h.listened() {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{c}.Sanitize()); err != nil {
			return err
		}
	}
	h.start()
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		h.publish(Notification{Channel: n.Channel, Payload: n.Payload})
	}
}

// format turns a notification into an SSE message. A payload is one line
// of JSON; a line break would still give one data line per line.
func format(name, data string) []byte {
	var b strings.Builder
	b.Grow(len("event: \n\n") + len(name) + len(data) + len("data: \n"))
	b.WriteString("event: ")
	b.WriteString(name)
	b.WriteByte('\n')
	for line := range strings.SplitSeq(data, "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

func (h *Hub) start() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listening = true
}

// stop ends every open stream and refuses new ones until the listener runs
// again.
func (h *Hub) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listening = false
	for s := range h.streams {
		delete(h.streams, s)
		close(s)
	}
	for s := range h.subs {
		delete(h.subs, s)
		close(s)
	}
}

// publish sends n to every subscription, and to every open stream when it
// carries n's channel. A stream or subscription that is too far behind is
// ended, so one slow browser never holds up the others.
func (h *Hub) publish(n Notification) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.Contains(channels, n.Channel) && len(h.streams) > 0 {
		msg := format(n.Channel, n.Payload)
		for s := range h.streams {
			select {
			case s <- msg:
			default:
				delete(h.streams, s)
				close(s)
				h.log.Warn("ended an event stream that fell behind")
			}
		}
	}
	for s := range h.subs {
		select {
		case s <- n:
		default:
			delete(h.subs, s)
			close(s)
			h.log.Warn("ended an event subscription that fell behind")
		}
	}
}

// Subscription receives every notification the hub hears, until it is
// closed or the hub ends it: C is then closed. The hub ends every
// subscription when it loses its listener, and one that falls too far
// behind; its holder should end its own stream, as the session streams
// end.
type Subscription struct {
	C <-chan Notification
	h *Hub
	c chan Notification
}

// Subscribe opens a subscription, or returns false while the hub isn't
// listening.
func (h *Hub) Subscribe() (*Subscription, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.listening {
		return nil, false
	}
	c := make(chan Notification, backlog)
	h.subs[c] = struct{}{}
	return &Subscription{C: c, h: h, c: c}, true
}

// Close ends the subscription, unless the hub already did.
func (s *Subscription) Close() {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	if _, ok := s.h.subs[s.c]; ok {
		delete(s.h.subs, s.c)
		close(s.c)
	}
}

// KeepAlive is how often a stream should send something while idle, so
// proxies keep it open.
func (h *Hub) KeepAlive() time.Duration {
	return h.keepAlive
}

// subscribe opens a stream, or returns false while the hub isn't listening.
func (h *Hub) subscribe() (chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.listening {
		return nil, false
	}
	s := make(chan []byte, backlog)
	h.streams[s] = struct{}{}
	return s, true
}

// unsubscribe closes s, unless the hub already did.
func (h *Hub) unsubscribe(s chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.streams[s]; ok {
		delete(h.streams, s)
		close(s)
	}
}

// Routes returns GET /api/events for signed-in users. It is a GET, so it
// needs no CSRF token.
func (h *Hub) Routes(a *auth.Auth) map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/events": a.RequireUser(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			h.serve(w, r, a)
		}),
	}
}

// serve streams events until the browser goes away, the server shuts down,
// the hub ends the stream, or the session ends. The session is checked
// again with every keep-alive, so signing out or disabling the account ends
// the stream within one interval.
func (h *Hub) serve(w http.ResponseWriter, r *http.Request, a *auth.Auth) {
	s, ok := h.subscribe()
	if !ok {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, apiError{Error: "Live updates are not available right now. Try again in a moment."})
		return
	}
	defer h.unsubscribe(s)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	// The first comment goes out at once, so the browser knows the stream
	// is open and reads the current state.
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	tick := time.NewTicker(h.keepAlive)
	defer tick.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-s:
			if !open {
				return
			}
			_, err = w.Write(msg)
		case <-tick.C:
			// A failed lookup keeps the stream; only a session that is
			// gone ends it.
			if _, signedIn, lookupErr := a.SessionUser(r); lookupErr == nil && !signedIn {
				return
			}
			_, err = io.WriteString(w, ": keep-alive\n\n")
		}
		if err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// open reports how many streams and subscriptions are open. For tests.
func (h *Hub) open() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.streams) + len(h.subs)
}
