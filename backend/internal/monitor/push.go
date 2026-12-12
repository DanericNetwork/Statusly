package monitor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Push monitors (a check.Pushed type) don't check anything themselves: a
// cron job or a service calls GET or POST /api/push/{token}, and each call
// records a result. The call needs no session or CSRF token; the token is
// the key. Each push moves the monitor's next run to its interval plus its
// grace from then, so the check engine only runs it when a push is
// overdue, and records that as down.

// The push route's rate limits. A heartbeat calls about once a minute, so
// a monitor's limit leaves room for retries and a few jobs sharing one
// token. The client IP's limit is higher, for many jobs behind one address,
// and it is taken before the token is looked up, so guessing tokens is slow.
const (
	pushEveryMonitor = 2 * time.Second
	pushBurstMonitor = 10
	pushEveryIP      = 100 * time.Millisecond
	pushBurstIP      = 100
)

// maxPushToken bounds the token in the path; a longer one is unknown
// without a lookup. Tokens are rand.Text, 26 characters.
const maxPushToken = 64

// PushTokenContext binds a stored push token to its column.
const PushTokenContext = "monitor_push_token"

// pushDownMessage is a down push's message when it sends none.
const pushDownMessage = "The push reported down."

// errNotPushed means a push token was asked of a monitor that isn't a push
// monitor.
var errNotPushed = errors.New("monitor: not a push monitor")

// pushed returns a type's check.Pushed, when its results are pushed.
func (s *Service) pushed(typ string) (check.Pushed, bool) {
	c, ok := s.checks.Lookup(typ)
	if !ok {
		return nil, false
	}
	p, ok := c.(check.Pushed)
	return p, ok
}

// wait is how long a monitor's location waits for its next run: the
// interval, plus the grace of a push monitor.
func (s *Service) wait(row store.Monitor) time.Duration {
	d := time.Duration(row.IntervalSeconds) * time.Second
	if p, ok := s.pushed(row.Type); ok {
		d += p.Grace(row.Config)
	}
	return d
}

// firstRun is when a new or resumed monitor runs first: at once, or for a
// push monitor at its first deadline, so it isn't down before it could be
// called.
func (s *Service) firstRun(row store.Monitor, now time.Time) time.Time {
	if _, ok := s.pushed(row.Type); ok {
		return now.Add(s.wait(row))
	}
	return now
}

// newPushToken makes a push token: the encrypted token to store and its
// SHA-256 to find it by.
func (s *Service) newPushToken() (*string, []byte, error) {
	token := rand.Text()
	sealed, err := s.box.Encrypt([]byte(token), PushTokenContext)
	if err != nil {
		return nil, nil, fmt.Errorf("seal push token: %w", err)
	}
	return &sealed, pushTokenHash(token), nil
}

func pushTokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// pushURL decrypts a stored push token and returns it with the URL to call.
// A token that can't be decrypted (another APP_SECRET_KEY) shows as none;
// regenerating it makes a new one.
func (s *Service) pushURL(id int64, sealed string) (token, pushURL string) {
	plain, err := s.box.Decrypt(sealed, PushTokenContext)
	if err != nil {
		s.log.Warn("can't decrypt a push token", "monitor_id", id, "error", err)
		return "", ""
	}
	token = string(plain)
	base := ""
	if s.publicURL != nil {
		base = strings.TrimRight(s.publicURL(), "/")
	}
	return token, base + "/api/push/" + token
}

// regeneratePushToken gives a push monitor a new token; the old URL stops
// working at once.
func (s *Service) regeneratePushToken(ctx context.Context, id int64) (store.Monitor, error) {
	var row store.Monitor
	token, hash, err := s.newPushToken()
	if err != nil {
		return row, err
	}
	now := s.now()
	err = s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if _, ok := s.pushed(old.Type); !ok {
			return errNotPushed
		}
		row, err = q.SetMonitorPushToken(ctx, store.SetMonitorPushTokenParams{
			ID: id, PushToken: token, PushTokenHash: hash, Now: now,
		})
		return err
	})
	return row, err
}

// pushReport is what one push says.
type pushReport struct {
	status  check.Status
	message string
	latency *int32
}

// parsePush reads a push's query: status (up, the default, or down), msg
// and ping (the latency in milliseconds). It returns what is wrong, or "".
func parsePush(query url.Values) (pushReport, string) {
	var p pushReport
	switch strings.ToLower(strings.TrimSpace(query.Get("status"))) {
	case "", "up":
		p.status = check.Up
	case "down":
		p.status = check.Down
	default:
		return p, "Use status=up or status=down."
	}
	p.message = check.Message(query.Get("msg"))
	if p.status == check.Down && p.message == "" {
		p.message = pushDownMessage
	}
	if raw := strings.TrimSpace(query.Get("ping")); raw != "" {
		ms, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(ms) || ms < 0 || ms > math.MaxInt32 {
			return p, "Use ping=<milliseconds>, a number of 0 or more."
		}
		latency := int32(math.Round(ms))
		p.latency = &latency
	}
	return p, ""
}

// servePush records one push. It answers 404 for an unknown token, 400 for
// a bad query and 429 over a rate limit. A paused monitor keeps nothing
// but still answers 200, so a job doesn't fail while its monitor is paused.
func (s *Service) servePush(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if ip, ok := clientip.From(r); ok {
		if allowed, wait := s.pushByIP.Allow(ip.String()); !allowed {
			writeThrottled(w, wait)
			return
		}
	}

	token := r.PathValue("token")
	if token == "" || len(token) > maxPushToken {
		writePushNotFound(w)
		return
	}
	hash := pushTokenHash(token)
	id, err := s.q.GetMonitorIDByPushToken(r.Context(), hash)
	if errors.Is(err, pgx.ErrNoRows) {
		writePushNotFound(w)
		return
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("find push token: %w", err))
		return
	}
	if allowed, wait := s.pushByMonitor.Allow(strconv.FormatInt(id, 10)); !allowed {
		writeThrottled(w, wait)
		return
	}

	p, problem := parsePush(r.URL.Query())
	if problem != "" {
		writeError(w, http.StatusBadRequest, apiError{Error: problem})
		return
	}
	switch err := s.push(r.Context(), id, hash, p); {
	case errors.Is(err, errNotFound):
		writePushNotFound(w)
	case err != nil:
		s.internalError(w, r, fmt.Errorf("record push: %w", err))
	default:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// push records a push as a result of the master location and moves the
// monitor's next deadline to its interval plus grace from now. A token
// regenerated since it was looked up is errNotFound.
func (s *Service) push(ctx context.Context, id int64, hash []byte, p pushReport) error {
	now := s.now()
	return s.inTx(ctx, func(q *store.Queries) error {
		m, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if !bytes.Equal(m.PushTokenHash, hash) {
			return errNotFound
		}
		if m.Paused {
			return nil
		}
		loc, err := q.GetMonitorLocationForUpdate(ctx, store.GetMonitorLocationForUpdateParams{MonitorID: id, Location: LocationMaster})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := s.apply(ctx, q, m, loc, outcome{at: now, status: p.status, message: p.message, latency: p.latency}); err != nil {
			return err
		}
		return q.SetMonitorRuns(ctx, store.SetMonitorRunsParams{MonitorID: id, NextRunAt: now.Add(s.wait(m))})
	})
}

func writePushNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This push token doesn't exist."})
}

// writeThrottled answers 429 with Retry-After in whole seconds, rounded up.
func writeThrottled(w http.ResponseWriter, wait time.Duration) {
	secs := int64((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
	writeError(w, http.StatusTooManyRequests, apiError{Error: "Too many pushes. Slow down and try again.", Code: "too_many_requests"})
}

// PushURL returns the URL the monitor id is pushed to, or "" when it isn't
// a push monitor or its token can't be decrypted.
func (s *Service) PushURL(ctx context.Context, id int64) (string, error) {
	row, err := s.q.GetMonitor(ctx, id)
	if err != nil {
		return "", err
	}
	if row.PushToken == nil {
		return "", nil
	}
	_, u := s.pushURL(row.ID, *row.PushToken)
	return u, nil
}
