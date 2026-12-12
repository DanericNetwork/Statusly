package transfer

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/move"
)

// The timings of a direct transfer on the old master.
const (
	// maxWrongCodes wrong codes in a row lock the transfer routes for
	// lockFor, whatever code comes next.
	maxWrongCodes = 5
	lockFor       = 15 * time.Minute
	// streamGrace is how long move mode outlives a stream that stopped
	// without a word: the stream pushes the deadline forward every
	// heartbeat while it runs.
	streamGrace = 15 * time.Minute
	heartbeat   = 10 * time.Second
	// reportWait is how long the old master waits, after the whole export
	// went out, for the new server to report that the restore worked.
	reportWait = time.Hour
	// sweepEvery is how often Run ends the move of a failed transfer.
	sweepEvery = 15 * time.Second
)

// Mover is move mode (move.Mode), as a direct transfer uses it.
type Mover interface {
	Start(ctx context.Context) (time.Time, error)
	Since() (time.Time, bool)
	CancelSince(ctx context.Context, since time.Time) error
	MarkMoved(ctx context.Context, url string) error
}

// SenderConfig holds what the old master's side needs besides the database.
type SenderConfig struct {
	// PublicURL is this master's URL, which goes into the code.
	PublicURL func() string
	// SiteName is shown to the new server's admin.
	SiteName func() string
	Logger   *slog.Logger
}

// Sender is the old master's side of a direct transfer: the admin's
// transfer code, and the routes the new server pulls the export from.
type Sender struct {
	pool  *pgxpool.Pool
	src   Source
	move  Mover
	cfg   SenderConfig
	log   *slog.Logger
	now   func() time.Time
	sweep sync.Mutex
	// sent counts the bytes of the stream this backend sends, -1 when it
	// sends none.
	sent atomic.Int64
}

// NewSender returns the old master's side of a direct transfer.
func NewSender(pool *pgxpool.Pool, src Source, mover Mover, cfg SenderConfig) *Sender {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &Sender{pool: pool, src: src, move: mover, cfg: cfg, log: cfg.Logger.With("area", "transfer"), now: time.Now}
	s.sent.Store(-1)
	return s
}

// The states of the code on the old master.
const (
	sendNone    = "none"    // no code
	sendReady   = "ready"   // a code waits for the new server
	sendExpired = "expired" // the code was never used, and expired
	sendSending = "sending" // the export streams to the new server
	sendWaiting = "waiting" // the export went out; the new server restores it
	sendDone    = "done"    // the new server reported success
	sendFailed  = "failed"  // the transfer failed or was cancelled
)

// codeRow is the transfer_code row.
type codeRow struct {
	hash        []byte
	createdAt   *time.Time
	expiresAt   *time.Time
	usedAt      *time.Time
	movingSince *time.Time
	ownMove     bool
	deadline    *time.Time
	sentAt      *time.Time
	doneAt      *time.Time
	newURL      *string
	failedAt    *time.Time
	errText     *string
	wrong       int
	lockedUntil *time.Time
}

const codeColumns = `secret_hash, created_at, expires_at, used_at, moving_since, own_move, deadline,
	sent_at, done_at, new_url, failed_at, error, wrong_attempts, locked_until`

func scanCode(row pgx.Row) (codeRow, error) {
	var c codeRow
	err := row.Scan(&c.hash, &c.createdAt, &c.expiresAt, &c.usedAt, &c.movingSince, &c.ownMove, &c.deadline,
		&c.sentAt, &c.doneAt, &c.newURL, &c.failedAt, &c.errText, &c.wrong, &c.lockedUntil)
	return c, err
}

// inFlight reports whether the code was used and the transfer has no
// outcome yet.
func (c codeRow) inFlight() bool {
	return c.usedAt != nil && c.doneAt == nil && c.failedAt == nil
}

func (c codeRow) state(now time.Time) string {
	switch {
	case c.doneAt != nil:
		return sendDone
	case c.failedAt != nil:
		return sendFailed
	case c.sentAt != nil:
		return sendWaiting
	case c.usedAt != nil:
		return sendSending
	case c.hash == nil:
		return sendNone
	case c.expiresAt != nil && !now.Before(*c.expiresAt):
		return sendExpired
	}
	return sendReady
}

// SendStatus is the answer of the admin's code routes.
type SendStatus struct {
	State string `json:"state"`
	// Code is the transfer code, only in the answer that made it.
	Code      string     `json:"code,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	SentAt    *time.Time `json:"sent_at,omitempty"`
	// Deadline is when move mode ends by itself, unless the new server
	// reports success first.
	Deadline *time.Time `json:"deadline,omitempty"`
	// SentBytes counts what went out so far, when this backend sends.
	SentBytes *int64 `json:"sent_bytes,omitempty"`
	NewURL    string `json:"new_url,omitempty"`
	// SameURL is set when NewURL is this server's own URL: the move kept
	// the domain, so only the DNS has to change.
	SameURL bool   `json:"same_url,omitempty"`
	Error   string `json:"error,omitempty"`
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (s *Sender) view(c codeRow) SendStatus {
	v := SendStatus{
		State: c.state(s.now()), CreatedAt: utc(c.createdAt), ExpiresAt: utc(c.expiresAt), StartedAt: utc(c.usedAt),
		SentAt: utc(c.sentAt),
	}
	if c.hash == nil && c.usedAt == nil {
		v.CreatedAt, v.ExpiresAt = nil, nil
	}
	if c.usedAt != nil && c.doneAt == nil {
		v.Deadline = utc(c.deadline)
	}
	if v.State == sendSending {
		if n := s.sent.Load(); n >= 0 {
			v.SentBytes = &n
		}
	}
	if c.newURL != nil {
		v.NewURL = *c.newURL
		v.SameURL = move.SameURL(v.NewURL, s.cfg.PublicURL())
	}
	if c.errText != nil {
		v.Error = *c.errText
	}
	return v
}

func (s *Sender) read(ctx context.Context, q database.Querier) (codeRow, error) {
	c, err := scanCode(q.QueryRow(ctx, `SELECT `+codeColumns+` FROM transfer_code`))
	if err != nil {
		return c, fmt.Errorf("read the transfer code: %w", err)
	}
	return c, nil
}

// AdminRoutes returns the admin's code routes on /api/admin/transfer/code:
// GET says where the code stands, POST makes a new one (and shows it, this
// once), DELETE discards it or cancels the transfer under way.
func (s *Sender) AdminRoutes(a *auth.Auth) map[string]http.Handler {
	admin := func(write bool, h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			if !write {
				h(w, r, u)
				return
			}
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/transfer/code":    admin(false, s.serveCodeStatus),
		"POST /api/admin/transfer/code":   admin(true, s.serveCreateCode),
		"DELETE /api/admin/transfer/code": admin(true, s.serveDiscardCode),
	}
}

// Routes returns the routes the new server calls, with the code's secret as
// bearer token: GET /api/transfer (what the old master is), GET
// /api/transfer/stream (enter move mode and send the export) and POST
// /api/transfer/report (how the restore went).
func (s *Sender) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/transfer":         http.HandlerFunc(s.serveInfo),
		"GET /api/transfer/stream":  http.HandlerFunc(s.serveStream),
		"POST /api/transfer/report": http.HandlerFunc(s.serveReport),
	}
}

func (s *Sender) serveCodeStatus(w http.ResponseWriter, r *http.Request, _ auth.User) {
	c, err := s.read(r.Context(), s.pool)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.view(c))
}

func (s *Sender) serveCreateCode(w http.ResponseWriter, r *http.Request, u auth.User) {
	ctx := r.Context()
	code, v, err := s.CreateCode(ctx)
	switch {
	case errors.Is(err, errNoPublicURL):
		writeError(w, http.StatusConflict, apiError{Error: errNoPublicURL.Error(), Code: "no_public_url"})
		return
	case errors.Is(err, errTransferRunning):
		writeError(w, http.StatusConflict, apiError{Error: errTransferRunning.Error(), Code: "transfer_running"})
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	}
	s.log.InfoContext(ctx, "transfer code created", "user_id", u.ID, "expires_at", v.ExpiresAt)
	v.Code = code.String()
	writeJSON(w, http.StatusOK, v)
}

var errNoPublicURL = errors.New("set this server's public URL in the settings first: the new server connects to it")

// CreateCode makes a new transfer code, which replaces the old one. It
// refuses while a transfer is under way.
func (s *Sender) CreateCode(ctx context.Context) (Code, SendStatus, error) {
	publicURL := strings.TrimSpace(s.cfg.PublicURL())
	if publicURL == "" {
		return Code{}, SendStatus{}, errNoPublicURL
	}
	code, err := newCode(publicURL)
	if err != nil {
		return Code{}, SendStatus{}, err
	}
	hash := sha256.Sum256([]byte(code.Secret))
	var c codeRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c, err = scanCode(tx.QueryRow(ctx, `SELECT `+codeColumns+` FROM transfer_code FOR UPDATE`))
		if err != nil {
			return err
		}
		if c.inFlight() {
			return errTransferRunning
		}
		c, err = scanCode(tx.QueryRow(ctx, `UPDATE transfer_code SET secret_hash = $1, created_at = now(),
			expires_at = now() + make_interval(secs => $2), used_at = NULL, moving_since = NULL, own_move = false,
			deadline = NULL, sent_at = NULL, done_at = NULL, new_url = NULL, failed_at = NULL, error = NULL
			RETURNING `+codeColumns, hash[:], CodeTTL.Seconds()))
		return err
	})
	if err != nil {
		return Code{}, SendStatus{}, err
	}
	return code, s.view(c), nil
}

var errTransferRunning = errors.New("a transfer is under way: cancel it first")

// serveDiscardCode discards the code. A transfer under way is cancelled
// instead: it fails, and the move it started ends at once.
func (s *Sender) serveDiscardCode(w http.ResponseWriter, r *http.Request, u auth.User) {
	ctx := r.Context()
	tag, err := s.pool.Exec(ctx, `UPDATE transfer_code SET failed_at = now(), error = 'cancelled by an admin', deadline = now()
		WHERE used_at IS NOT NULL AND done_at IS NULL AND failed_at IS NULL`)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tag.RowsAffected() > 0 {
		s.log.WarnContext(ctx, "transfer cancelled by an admin", "user_id", u.ID)
		s.Sweep(ctx)
	} else if _, err := s.pool.Exec(ctx, `UPDATE transfer_code SET secret_hash = NULL, created_at = NULL, expires_at = NULL,
		used_at = NULL, moving_since = NULL, own_move = false, deadline = NULL, sent_at = NULL, done_at = NULL,
		new_url = NULL, failed_at = NULL, error = NULL`); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.serveCodeStatus(w, r, u)
}

// The ways a bearer token is refused. Each one counts towards the lock.
var (
	errCodeWrong   = refusal{http.StatusUnauthorized, "code_wrong", "This transfer code is wrong."}
	errCodeExpired = refusal{http.StatusUnauthorized, "code_expired", "This transfer code has expired. Create a new one on the old server."}
	errCodeUsed    = refusal{http.StatusUnauthorized, "code_used", "This transfer code was already used. Create a new one on the old server."}
	errNoTransfer  = refusal{http.StatusConflict, "transfer_over", "This transfer is over: it was cancelled or timed out on the old server."}
)

// refusal is a refused bearer token.
type refusal struct {
	status int
	code   string
	msg    string
}

func (e refusal) Error() string { return e.msg }

// lockedError means too many wrong codes locked the routes.
type lockedError struct{ until time.Time }

func (e lockedError) Error() string {
	return "too many wrong transfer codes: try again later"
}

// purpose is what a bearer token is checked for.
type purpose int

const (
	forInfo   purpose = iota // the code must be unused and valid
	forStream                // likewise, and using it spends it
	forReport                // the code must be the one of the transfer under way
)

// authorize checks the request's bearer token for p, under the row's lock,
// and runs then (if set) in the same transaction. A refused token counts
// towards the lock, which holds even for the right code.
func (s *Sender) authorize(ctx context.Context, r *http.Request, p purpose, then func(pgx.Tx, codeRow) error) (string, codeRow, error) {
	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	secret = strings.TrimSpace(secret)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", codeRow{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	c, err := scanCode(tx.QueryRow(ctx, `SELECT `+codeColumns+` FROM transfer_code FOR UPDATE`))
	if err != nil {
		return "", c, fmt.Errorf("read the transfer code: %w", err)
	}
	now := s.now()
	if c.lockedUntil != nil && now.Before(*c.lockedUntil) {
		return "", c, lockedError{until: *c.lockedUntil}
	}

	why := s.check(c, secret, p, now)
	if why != nil {
		var locked *time.Time
		if err := tx.QueryRow(ctx, `UPDATE transfer_code SET
			wrong_attempts = CASE WHEN wrong_attempts + 1 >= $1 THEN 0 ELSE wrong_attempts + 1 END,
			locked_until = CASE WHEN wrong_attempts + 1 >= $1 THEN now() + make_interval(secs => $2) ELSE locked_until END
			RETURNING locked_until`, maxWrongCodes, lockFor.Seconds()).Scan(&locked); err != nil {
			return "", c, err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", c, err
		}
		if locked != nil && now.Before(*locked) {
			s.log.WarnContext(ctx, "too many wrong transfer codes: the transfer routes are locked", "until", *locked)
			return "", c, lockedError{until: *locked}
		}
		return "", c, why
	}
	if c.wrong > 0 {
		if _, err := tx.Exec(ctx, `UPDATE transfer_code SET wrong_attempts = 0`); err != nil {
			return "", c, err
		}
	}
	if then != nil {
		if err := then(tx, c); err != nil {
			return "", c, err
		}
	}
	return secret, c, tx.Commit(ctx)
}

// check returns why secret doesn't open the row for p, or nil.
func (s *Sender) check(c codeRow, secret string, p purpose, now time.Time) error {
	if secret == "" {
		return errCodeWrong
	}
	hash := sha256.Sum256([]byte(secret))
	if c.hash == nil || subtle.ConstantTimeCompare(hash[:], c.hash) != 1 {
		return errCodeWrong
	}
	if p == forReport {
		// A failed transfer still hears a failure report: it ends the move
		// at once instead of at the deadline.
		if c.usedAt == nil || c.doneAt != nil {
			return errNoTransfer
		}
		return nil
	}
	if c.usedAt != nil {
		return errCodeUsed
	}
	if c.expiresAt == nil || !now.Before(*c.expiresAt) {
		return errCodeExpired
	}
	return nil
}

// refuse answers a refused bearer token.
func (s *Sender) refuse(w http.ResponseWriter, r *http.Request, err error) {
	var ref refusal
	var locked lockedError
	switch {
	case errors.As(err, &locked):
		secs := int(time.Until(locked.until).Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
		writeError(w, http.StatusTooManyRequests, apiError{Error: locked.Error(), Code: "transfer_locked"})
	case errors.As(err, &ref):
		writeError(w, ref.status, apiError{Error: ref.msg, Code: ref.code})
	default:
		s.internalError(w, r, err)
	}
}

func (s *Sender) serveInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	if _, _, err := s.authorize(ctx, r, forInfo, nil); err != nil {
		s.refuse(w, r, err)
		return
	}
	info, err := s.info(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Sender) info(ctx context.Context) (SourceInfo, error) {
	info := SourceInfo{Name: s.cfg.SiteName(), URL: strings.TrimRight(s.cfg.PublicURL(), "/"), Version: s.src.Version}
	schema, err := database.ReadSchema(ctx, s.pool)
	if err != nil {
		return info, err
	}
	info.SchemaVersion = schema.Current
	err = s.pool.QueryRow(ctx, `SELECT id::text, pg_database_size(current_database()) FROM instance`).
		Scan(&info.InstanceID, &info.DatabaseBytes)
	return info, err
}

// serveStream spends the code, enters move mode and streams a final export
// with history, encrypted with the code's secret. The export is the same
// format as an export file.
func (s *Sender) serveStream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "no-store")
	secret, _, err := s.authorize(ctx, r, forStream, func(tx pgx.Tx, _ codeRow) error {
		_, err := tx.Exec(ctx, `UPDATE transfer_code SET used_at = now(), deadline = now() + make_interval(secs => $1),
			moving_since = NULL, own_move = false, sent_at = NULL, done_at = NULL, new_url = NULL, failed_at = NULL, error = NULL`,
			streamGrace.Seconds())
		return err
	})
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	bg := context.WithoutCancel(ctx)
	if err := s.enterMoveMode(ctx); err != nil {
		s.fail(bg, "move mode didn't start: "+err.Error(), true)
		s.internalError(w, r, err)
		return
	}
	s.log.WarnContext(ctx, "transfer started: this server is in move mode and sends its export")

	// The stream stops when the transfer is cancelled, here or on another
	// backend: the heartbeat finds it no longer in flight.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.keepAlive(ctx, cancel)

	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.sent.Store(0)
	defer s.sent.Store(-1)
	cw := &sendCounter{w: w, n: &s.sent}
	start := time.Now()
	m, err := Export(ctx, s.pool, s.src, ExportOptions{Passphrase: secret, History: true}, cw)
	if err != nil {
		s.log.ErrorContext(bg, "transfer stream failed", "error", err, "bytes", s.sent.Load())
		s.fail(bg, "the stream broke: "+err.Error(), false)
		if !cw.started {
			writeError(w, http.StatusInternalServerError, apiError{Error: "The export failed: " + err.Error(), Code: "export_failed"})
			return
		}
		// The new server sees a broken stream, never a short file.
		panic(http.ErrAbortHandler)
	}
	if _, err := s.pool.Exec(bg, `UPDATE transfer_code SET sent_at = now(), deadline = now() + make_interval(secs => $1)
		WHERE used_at IS NOT NULL AND done_at IS NULL AND failed_at IS NULL`, reportWait.Seconds()); err != nil {
		s.log.ErrorContext(bg, "can't record the sent transfer", "error", err)
	}
	s.log.InfoContext(bg, "transfer stream sent; waiting for the new server to report", "bytes", s.sent.Load(),
		"tables", len(m.Tables), "duration", time.Since(start).Round(time.Millisecond))
}

// enterMoveMode starts move mode, or joins the one an admin started, and
// records which.
func (s *Sender) enterMoveMode(ctx context.Context) error {
	since, err := s.move.Start(ctx)
	own := true
	if errors.Is(err, move.ErrAlreadyMoving) {
		var ok bool
		if since, ok = s.move.Since(); !ok {
			return err
		}
		own, err = false, nil
	}
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE transfer_code SET moving_since = $1, own_move = $2`, since, own)
	return err
}

// keepAlive pushes the deadline forward while the stream runs, and cancels
// it once the transfer is no longer in flight.
func (s *Sender) keepAlive(ctx context.Context, cancel context.CancelFunc) {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		tag, err := s.pool.Exec(ctx, `UPDATE transfer_code SET deadline = now() + make_interval(secs => $1)
			WHERE used_at IS NOT NULL AND sent_at IS NULL AND done_at IS NULL AND failed_at IS NULL`, streamGrace.Seconds())
		if err != nil {
			continue
		}
		if tag.RowsAffected() == 0 {
			s.log.WarnContext(ctx, "transfer cancelled while streaming: stopping the stream")
			cancel()
			return
		}
	}
}

// fail records the transfer as failed. now ends its move at once; else the
// move ends at the deadline.
func (s *Sender) fail(ctx context.Context, why string, now bool) {
	q := `UPDATE transfer_code SET failed_at = now(), error = $1 WHERE used_at IS NOT NULL AND done_at IS NULL AND failed_at IS NULL`
	if now {
		q = `UPDATE transfer_code SET failed_at = now(), error = $1, deadline = now()
			WHERE used_at IS NOT NULL AND done_at IS NULL AND failed_at IS NULL`
	}
	if _, err := s.pool.Exec(ctx, q, why); err != nil {
		s.log.ErrorContext(ctx, "can't record the failed transfer", "error", err)
	}
	if now {
		s.Sweep(ctx)
	}
}

// sendCounter counts the bytes written and whether any were.
type sendCounter struct {
	w       http.ResponseWriter
	n       *atomic.Int64
	started bool
}

func (c *sendCounter) Write(b []byte) (int, error) {
	c.started = true
	n, err := c.w.Write(b)
	c.n.Add(int64(n))
	return n, err
}

// serveReport hears how the restore went. Success keeps move mode on and
// records the new URL; failure ends the move at once.
func (s *Sender) serveReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send the report as JSON."})
		return
	}
	if in.OK {
		if u, err := url.Parse(in.NewURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Send the new server's URL.", Code: "new_url"})
			return
		}
	}
	var since *time.Time
	_, _, err := s.authorize(ctx, r, forReport, func(tx pgx.Tx, c codeRow) error {
		since = c.movingSince
		if in.OK {
			if c.failedAt != nil {
				return errNoTransfer
			}
			if c.sentAt == nil {
				return errNotSent
			}
			_, err := tx.Exec(ctx, `UPDATE transfer_code SET done_at = now(), new_url = $1, deadline = NULL`, in.NewURL)
			return err
		}
		if c.failedAt != nil {
			_, err := tx.Exec(ctx, `UPDATE transfer_code SET deadline = now()`)
			return err
		}
		why := strings.TrimSpace(in.Error)
		if why == "" {
			why = "the new server reported a failure"
		}
		_, err := tx.Exec(ctx, `UPDATE transfer_code SET failed_at = now(), error = $1, deadline = now()`, "the new server: "+clip(why, 500))
		return err
	})
	if errors.Is(err, errNotSent) {
		writeError(w, http.StatusConflict, apiError{Error: errNotSent.Error(), Code: "not_sent"})
		return
	}
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	if !in.OK {
		s.log.WarnContext(ctx, "the new server reports the transfer failed: ending move mode", "error", in.Error)
		s.Sweep(ctx)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if since != nil {
		if err := s.move.MarkMoved(ctx, in.NewURL); err != nil && !errors.Is(err, move.ErrNotMoving) {
			s.log.ErrorContext(ctx, "can't record the new URL", "error", err)
		}
	}
	s.log.WarnContext(ctx, "transfer finished: this server moved", "new_url", in.NewURL)
	w.WriteHeader(http.StatusNoContent)
}

var errNotSent = errors.New("the export wasn't sent completely")

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Run ends the move of every failed or timed-out transfer, until ctx ends.
// It runs on every backend; the row's lock keeps them apart.
func (s *Sender) Run(ctx context.Context) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		s.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep fails a transfer that timed out or whose move was cancelled, and
// ends the move of a failed one once its deadline passed.
func (s *Sender) Sweep(ctx context.Context) {
	s.sweep.Lock()
	defer s.sweep.Unlock()
	if err := s.sweepOnce(ctx); err != nil && ctx.Err() == nil {
		s.log.WarnContext(ctx, "can't check the transfer", "error", err)
	}
}

func (s *Sender) sweepOnce(ctx context.Context) error {
	tag, err := s.pool.Exec(ctx, `UPDATE transfer_code SET failed_at = now(),
		error = CASE WHEN sent_at IS NULL THEN 'timed out: the stream stopped'
			ELSE 'timed out: the new server did not report back' END
		WHERE used_at IS NOT NULL AND done_at IS NULL AND failed_at IS NULL AND deadline <= now()`)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		s.log.WarnContext(ctx, "transfer timed out")
	}
	// An admin cancelled the move itself (on the move card).
	if _, err := s.pool.Exec(ctx, `UPDATE transfer_code t SET failed_at = now(), error = 'the move was cancelled',
		deadline = now(), own_move = false
		FROM instance i
		WHERE t.used_at IS NOT NULL AND t.done_at IS NULL AND t.failed_at IS NULL AND t.moving_since IS NOT NULL
			AND i.moving_since IS DISTINCT FROM t.moving_since`); err != nil {
		return err
	}

	var since time.Time
	err = s.pool.QueryRow(ctx, `UPDATE transfer_code SET own_move = false
		WHERE failed_at IS NOT NULL AND own_move AND moving_since IS NOT NULL AND deadline <= now()
		RETURNING moving_since`).Scan(&since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.move.CancelSince(ctx, since); err != nil && !errors.Is(err, move.ErrNotMoving) {
		// Try again on the next sweep.
		_, _ = s.pool.Exec(ctx, `UPDATE transfer_code SET own_move = true WHERE moving_since = $1`, since)
		return err
	}
	s.log.WarnContext(ctx, "the transfer failed: move mode ended, and this server works as before")
	return nil
}

func (s *Sender) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "transfer request failed", "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}
