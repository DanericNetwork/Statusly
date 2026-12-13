package display

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The routes a screen calls: no session, no CSRF token. A screen reads its
// display's data once, then keeps a stream open and reads the data again
// only when the stream says so, so the limits are low. They count per
// client IP, the stream's opens apart from the reads; a token's reads also
// count per token, so a leaked token can't be read hard from many
// addresses. Wrong tokens count against the client IP like any read.
const (
	readEveryIP     = time.Second
	readBurstIP     = 60
	readEveryToken  = 2 * time.Second
	readBurstToken  = 30
	streamEveryIP   = 5 * time.Second
	streamBurstIP   = 20
	tooManyRequests = "Too many requests. Slow down and try again."
)

// UseLive gives the service the hub its streams take their events from.
// Without one, the stream routes answer 503.
func (s *Service) UseLive(hub *events.Hub) *Service {
	hub.AlsoListen(ChangedChannel, incidentsChannel, maintenanceChannel)
	s.hub = hub
	return s
}

// UseVersion names the version the backend runs. The stream's hello event
// carries it, so a screen that has run since an older version loads the
// page again after a deploy.
func (s *Service) UseVersion(version string) *Service {
	s.version = version
	return s
}

// UseServers gives the service what reads servers with their metrics, for
// token displays. Without one, they show no servers.
func (s *Service) UseServers(servers ServerReader) *Service {
	s.servers = servers
	return s
}

// screenRoutes are the routes of the screens.
func (s *Service) screenRoutes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/public/displays/{slug}":        s.limit(&s.readByIP, s.servePublicScreen),
		"GET /api/public/displays/{slug}/events": s.limit(&s.streamByIP, s.servePublicStream),
		"GET /api/display-token/{token}":         s.limit(&s.readByIP, s.serveTokenScreen),
		"GET /api/display-token/{token}/events":  s.limit(&s.streamByIP, s.serveTokenStream),

		"GET /api/public/rotations/{slug}":        s.limit(&s.readByIP, s.servePublicRotation),
		"GET /api/public/rotations/{slug}/events": s.limit(&s.streamByIP, s.servePublicRotationStream),
		"GET /api/rotation-token/{token}":         s.limit(&s.readByIP, s.serveTokenRotation),
		"GET /api/rotation-token/{token}/events":  s.limit(&s.streamByIP, s.serveTokenRotationStream),
	}
}

// limit answers 429 to a client IP over *l, read at each request.
func (s *Service) limit(l **ratelimit.Limiter, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if ip, ok := clientip.From(r); ok {
			if allowed, wait := (*l).Allow(ip.String()); !allowed {
				writeTooMany(w, wait)
				return
			}
		}
		h(w, r)
	})
}

func writeTooMany(w http.ResponseWriter, wait time.Duration) {
	secs := int64((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
	writeError(w, http.StatusTooManyRequests, apiError{Error: tooManyRequests})
}

// opened is a display a screen opened: by its public link (tokenID 0) or
// with a token.
type opened struct {
	row     store.Display
	tokenID int64
}

// openPublic reads the display at the request's slug when its access is
// public. A token display is as unknown as a slug no display has.
func (s *Service) openPublic(ctx context.Context, slug string) (opened, error) {
	row, err := s.q.GetDisplayBySlug(ctx, slug)
	if err != nil {
		return opened{}, notFound(err)
	}
	if row.Access != accessPublic {
		return opened{}, errNotFound
	}
	return opened{row: row}, nil
}

// openToken reads the display a token opens.
func (s *Service) openToken(ctx context.Context, token string) (opened, error) {
	row, tokenID, err := s.byToken(ctx, token)
	return opened{row: row, tokenID: tokenID}, err
}

// writeOpenFailure answers for a display that can't be opened.
func (s *Service) writeOpenFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, apiError{Error: "This display doesn't exist, or the link no longer works."})
		return
	}
	s.internalError(w, r, err)
}

func (s *Service) servePublicScreen(w http.ResponseWriter, r *http.Request) {
	o, err := s.openPublic(r.Context(), r.PathValue("slug"))
	s.serveScreen(w, r, o, err)
}

func (s *Service) serveTokenScreen(w http.ResponseWriter, r *http.Request) {
	o, err := s.openToken(r.Context(), r.PathValue("token"))
	if err == nil && !s.allowToken(w, strconv.FormatInt(o.tokenID, 10)) {
		return
	}
	s.serveScreen(w, r, o, err)
}

// allowToken takes one read for a token, by its key, or answers 429 and
// returns false.
func (s *Service) allowToken(w http.ResponseWriter, key string) bool {
	if allowed, wait := s.readByToken.Allow(key); !allowed {
		writeTooMany(w, wait)
		return false
	}
	return true
}

// serveScreen answers with an opened display's data. HEAD only says
// whether it is there, for the web app's check before it renders the
// page.
func (s *Service) serveScreen(w http.ResponseWriter, r *http.Request, o opened, err error) {
	if err != nil {
		s.writeOpenFailure(w, r, err)
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	data, err := s.screen(r.Context(), o.row)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// A screen that polls instead of streaming (low-power mode) learns of
	// a deploy from this, as a streaming one does from hello.
	w.Header().Set(versionHeader, s.version)
	writeJSON(w, http.StatusOK, data)
}

// versionHeader names the backend's version on a screen's data.
const versionHeader = "X-Statusly-Version"

func (s *Service) servePublicStream(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	s.serveStream(w, r, func(ctx context.Context) (streamTarget, error) {
		o, err := s.openPublic(ctx, slug)
		return s.displayTarget(o), err
	})
}

func (s *Service) serveTokenStream(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	s.serveStream(w, r, func(ctx context.Context) (streamTarget, error) {
		o, err := s.openToken(ctx, token)
		return s.displayTarget(o), err
	})
}

// streamTarget is what a stream serves: a display, or a rotation of them.
type streamTarget struct {
	// stamp changes with every change of what the screen shows: hello
	// names it as updated_at.
	stamp time.Time
	// logKey and logID name it in the log.
	logKey string
	logID  int64
	// filter makes the filter of its events, once, as the stream opens.
	filter func(context.Context) (eventFilter, error)
}

// eventFilter turns the hub's notifications into a stream's events.
type eventFilter interface {
	// events returns the events a notification makes, perhaps none, and
	// whether the stream ends after them.
	events(n events.Notification) ([]streamEvent, bool)
}

type streamEvent struct {
	name string
	data []byte
}

// displayTarget is an opened display as a stream serves it.
func (s *Service) displayTarget(o opened) streamTarget {
	return streamTarget{
		stamp: o.row.UpdatedAt, logKey: "display_id", logID: o.row.ID,
		filter: func(ctx context.Context) (eventFilter, error) { return s.newFilter(ctx, o) },
	}
}

// events makes a display's one event, if any, from a notification.
func (f *filter) events(n events.Notification) ([]streamEvent, bool) {
	name, data, end := f.apply(n)
	if name == "" {
		return nil, false
	}
	return []streamEvent{{name: name, data: data}}, end
}

// serveStream streams a display's events, or a rotation's: the changes of
// its monitors and servers, by their keys, with as much as its access
// allows (see filter).
//
// The first event, "hello", names the display's updated_at, so a screen
// that read older data reads it again, and the backend's version, so a
// screen loads the page again after a deploy. A "changed" event means the
// display changed: the stream ends after it, and the screen reads the data
// again and opens a new stream. So does a revoked token's screen, which
// then finds its link gone. The display is opened again with every
// keep-alive too, in case a notification was missed. The keep-alive is a
// "ping" event, so a screen sees that its stream is alive.
func (s *Service) serveStream(w http.ResponseWriter, r *http.Request, open func(context.Context) (streamTarget, error)) {
	ctx := r.Context()
	target, err := open(ctx)
	if err != nil {
		s.writeOpenFailure(w, r, err)
		return
	}
	f, err := target.filter(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var sub *events.Subscription
	ok := false
	if s.hub != nil {
		sub, ok = s.hub.Subscribe()
	}
	if !ok {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, apiError{Error: "Live updates are not available right now. Try again in a moment."})
		return
	}
	defer sub.Close()

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	hello, _ := json.Marshal(helloEvent{UpdatedAt: target.stamp, Version: s.version})
	if err := writeEvent(w, rc, "hello", hello); err != nil {
		return
	}

	tick := time.NewTicker(s.hub.KeepAlive())
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case n, open := <-sub.C:
			if !open {
				return
			}
			evs, end := f.events(n)
			for _, e := range evs {
				if err := writeEvent(w, rc, e.name, e.data); err != nil {
					return
				}
			}
			if end {
				return
			}
		case <-tick.C:
			again, err := open(ctx)
			switch {
			case errors.Is(err, errNotFound), err == nil && !again.stamp.Equal(target.stamp):
				_ = writeEvent(w, rc, "changed", []byte("{}"))
				return
			case err != nil:
				// A failed lookup keeps the stream; only a display or
				// token that is gone ends it.
				s.log.WarnContext(ctx, "can't check a display stream", target.logKey, target.logID, "error", err)
			}
			// An event rather than a comment, which a browser's
			// EventSource never shows: a screen marks itself stale when
			// its stream goes quiet, as a connection can die unnoticed.
			if err := writeEvent(w, rc, "ping", []byte("{}")); err != nil {
				return
			}
		}
	}
}

// writeEvent writes one SSE event; data is one line of JSON.
func writeEvent(w io.Writer, rc *http.ResponseController, name string, data []byte) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data); err != nil {
		return err
	}
	return rc.Flush()
}

// helloEvent is the first event of a display's stream.
type helloEvent struct {
	UpdatedAt time.Time `json:"updated_at"`
	Version   string    `json:"version"`
}
