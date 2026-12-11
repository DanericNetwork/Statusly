// Package monitor owns monitors: what to check, how often and from where.
// It serves the /api/monitors routes and the push route, /api/push/{token}.
// Every write sends NOTIFY monitors_changed in its transaction, so the
// check engine picks the change up on commit.
//
// The instance is shared: every signed-in user sees and changes every
// monitor, so the handlers check no ownership.
package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Monitor statuses. A monitor in a maintenance window in effect is
// maintenance: it is still checked, but makes no status changes or alerts.
const (
	StatusPending     = "pending"
	StatusUp          = "up"
	StatusDown        = "down"
	StatusPaused      = "paused"
	StatusMaintenance = "maintenance"
)

// LocationMaster is the location of checks this backend runs itself.
const LocationMaster = "master"

// Limits and defaults.
const (
	// MinInterval keeps one instance from hammering a target or itself.
	MinInterval = 20
	// MaxInterval is a day; a slower check hardly monitors anything.
	MaxInterval     = 24 * 60 * 60
	DefaultInterval = 60
	DefaultTimeout  = 10
	MaxRetries      = 10
	MaxNameLength   = 100
	MaxTags         = 20
	MaxTagLength    = 40
	// MaxChannels bounds the notification channels of one monitor.
	MaxChannels = 50
)

// Service serves the monitor routes.
type Service struct {
	pool      *pgxpool.Pool
	q         *store.Queries
	checks    *check.Registry
	box       *crypt.Box
	publicURL func() string
	log       *slog.Logger
	now       func() time.Time
	// The push route's rate limits, per client IP and per monitor.
	pushByIP, pushByMonitor *ratelimit.Limiter
}

// New returns a Service backed by pool. checks holds the monitor types a
// monitor may have; box encrypts the secrets in their configs and the push
// tokens. publicURL is the site's address, read each time a push URL is
// shown. A nil logger means slog.Default().
func New(pool *pgxpool.Pool, checks *check.Registry, box *crypt.Box, publicURL func() string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool: pool, q: store.New(pool), checks: checks, box: box, publicURL: publicURL, log: logger, now: time.Now,
		pushByIP:      ratelimit.New(pushEveryIP, pushBurstIP),
		pushByMonitor: ratelimit.New(pushEveryMonitor, pushBurstMonitor),
	}
}

// Monitor is a monitor as the API returns it. Intervals and timeouts are in
// seconds. Secrets in Config are masked. A push monitor has its push token
// and the URL to call with it. ChannelIDs are the notification channels
// its alerts go to.
type Monitor struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Config          json.RawMessage `json:"config"`
	IntervalSeconds int32           `json:"interval_seconds"`
	TimeoutSeconds  int32           `json:"timeout_seconds"`
	Retries         int32           `json:"retries"`
	Paused          bool            `json:"paused"`
	Tags            []string        `json:"tags"`
	Status          string          `json:"status"`
	StatusSince     time.Time       `json:"status_since"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ChannelIDs      []int64         `json:"channel_ids"`
	PushToken       string          `json:"push_token,omitempty"`
	PushURL         string          `json:"push_url,omitempty"`
}

func (s *Service) monitorFrom(row store.Monitor, channelIDs []int64) Monitor {
	tags := row.Tags
	if tags == nil {
		tags = []string{}
	}
	if channelIDs == nil {
		channelIDs = []int64{}
	}
	m := Monitor{
		ID:              row.ID,
		Name:            row.Name,
		Type:            row.Type,
		Config:          s.masked(row.Type, row.Config),
		IntervalSeconds: row.IntervalSeconds,
		TimeoutSeconds:  row.TimeoutSeconds,
		Retries:         row.Retries,
		Paused:          row.Paused,
		Tags:            tags,
		Status:          row.Status,
		StatusSince:     row.StatusSince,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
		ChannelIDs:      channelIDs,
	}
	if row.PushToken != nil {
		m.PushToken, m.PushURL = s.pushURL(row.ID, *row.PushToken)
	}
	return m
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST); a new monitor without channel_ids
// gets the default notification channels.
type input struct {
	Name            *string         `json:"name"`
	Type            *string         `json:"type"`
	Config          json.RawMessage `json:"config"`
	IntervalSeconds *int32          `json:"interval_seconds"`
	TimeoutSeconds  *int32          `json:"timeout_seconds"`
	Retries         *int32          `json:"retries"`
	Tags            *[]string       `json:"tags"`
	ChannelIDs      *[]int64        `json:"channel_ids"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in.Name == nil && in.Type == nil && !present(in.Config) && in.IntervalSeconds == nil &&
		in.TimeoutSeconds == nil && in.Retries == nil && in.Tags == nil && in.ChannelIDs == nil
}

// present reports whether a JSON field was sent with a value other than null.
func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// values are a monitor's editable settings.
type values struct {
	name     string
	typ      string
	config   json.RawMessage
	interval int32
	timeout  int32
	retries  int32
	tags     []string
	// channelIDs are the channels to link, or nil to keep the links (an
	// update) or take the default channels (a new monitor). The links
	// live in their own table, so valuesFrom leaves this nil.
	channelIDs *[]int64
}

func defaults() values {
	return values{config: json.RawMessage("{}"), interval: DefaultInterval, timeout: DefaultTimeout, tags: []string{}}
}

func valuesFrom(row store.Monitor) values {
	return values{
		name:     row.Name,
		typ:      row.Type,
		config:   row.Config,
		interval: row.IntervalSeconds,
		timeout:  row.TimeoutSeconds,
		retries:  row.Retries,
		tags:     row.Tags,
	}
}

// apply copies the fields in sets onto v.
func (v *values) apply(in input) {
	if in.Name != nil {
		v.name = strings.TrimSpace(*in.Name)
	}
	if in.Type != nil {
		v.typ = strings.TrimSpace(*in.Type)
	}
	if present(in.Config) {
		v.config = in.Config
	}
	if in.IntervalSeconds != nil {
		v.interval = *in.IntervalSeconds
	}
	if in.TimeoutSeconds != nil {
		v.timeout = *in.TimeoutSeconds
	}
	if in.Retries != nil {
		v.retries = *in.Retries
	}
	if in.Tags != nil {
		v.tags = cleanTags(*in.Tags)
	}
	if in.ChannelIDs != nil {
		ids := cleanIDs(*in.ChannelIDs)
		v.channelIDs = &ids
	}
}

// cleanIDs drops repeats, keeping the order the ids were sent in.
func cleanIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// cleanTags trims the tags and drops empty ones and repeats, keeping the
// order they were sent in.
func cleanTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// validate returns what is wrong with v per field, or nil. Config problems
// come from the type's own checker, under "config.<setting>", or under
// "config" when they are about the config as a whole.
func (s *Service) validate(v values) map[string]string {
	fields := map[string]string{}
	switch n := utf8.RuneCountInString(v.name); {
	case n == 0:
		fields["name"] = "Enter a name."
	case n > MaxNameLength:
		fields["name"] = "Use at most " + strconv.Itoa(MaxNameLength) + " characters."
	}

	switch {
	case v.interval < MinInterval:
		fields["interval_seconds"] = "Use an interval of at least " + strconv.Itoa(MinInterval) + " seconds."
	case v.interval > MaxInterval:
		fields["interval_seconds"] = "Use an interval of at most a day (" + strconv.Itoa(MaxInterval) + " seconds)."
	}
	switch {
	case v.timeout < 1:
		fields["timeout_seconds"] = "Use a timeout of at least 1 second."
	case v.timeout >= v.interval:
		fields["timeout_seconds"] = "Use a timeout shorter than the interval."
	}
	if v.retries < 0 || v.retries > MaxRetries {
		fields["retries"] = "Use 0 to " + strconv.Itoa(MaxRetries) + " retries."
	}

	switch {
	case len(v.tags) > MaxTags:
		fields["tags"] = "Use at most " + strconv.Itoa(MaxTags) + " tags."
	default:
		for _, t := range v.tags {
			if utf8.RuneCountInString(t) > MaxTagLength {
				fields["tags"] = "Keep each tag to " + strconv.Itoa(MaxTagLength) + " characters."
				break
			}
		}
	}
	if v.channelIDs != nil && len(*v.channelIDs) > MaxChannels {
		fields["channel_ids"] = "Use at most " + strconv.Itoa(MaxChannels) + " channels."
	}

	checker, known := s.checks.Lookup(v.typ)
	switch {
	case v.typ == "":
		fields["type"] = "Choose a monitor type."
	case !known:
		fields["type"] = "This monitor type doesn't exist."
	case !isObject(v.config):
		fields["config"] = "Send the settings as a JSON object."
	default:
		err := checker.Validate(v.config)
		if fe, ok := errors.AsType[check.FieldErrors](err); ok {
			for k, msg := range fe {
				fields["config."+k] = msg
			}
		} else if err != nil {
			fields["config"] = err.Error()
		}
	}

	if len(fields) == 0 {
		return nil
	}
	return fields
}

func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

// errNotFound means the monitor in the URL doesn't exist.
var errNotFound = errors.New("monitor: not found")

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "monitor: invalid" }

// inTx runs f in a transaction.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
}

// lock reads a monitor and locks it until the transaction ends.
func lock(ctx context.Context, q *store.Queries, id int64) (store.Monitor, error) {
	row, err := q.GetMonitorForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	return row, err
}

// notifyChanged wakes the check engine once the transaction commits.
func notifyChanged(ctx context.Context, q *store.Queries, id int64) error {
	return q.NotifyMonitorsChanged(ctx, strconv.FormatInt(id, 10))
}

// linkChannels sets the notification channels of a monitor to ids, in q's
// transaction. A new monitor with nil ids gets the default channels; an
// existing one keeps its links. An id that isn't a channel is an
// *invalidError.
func linkChannels(ctx context.Context, q *store.Queries, id int64, ids *[]int64, created bool) error {
	if ids == nil {
		if created {
			return q.AddDefaultMonitorChannels(ctx, id)
		}
		return nil
	}
	found, err := q.LockNotificationChannels(ctx, *ids)
	if err != nil {
		return err
	}
	if len(found) != len(*ids) {
		return &invalidError{fields: map[string]string{"channel_ids": "Choose channels that exist."}}
	}
	if !created {
		if err := q.DeleteMonitorChannels(ctx, id); err != nil {
			return err
		}
	}
	return q.AddMonitorChannels(ctx, store.AddMonitorChannelsParams{MonitorID: id, ChannelIds: *ids})
}

// create stores a new monitor with its master location, due at once (a
// push monitor at its first deadline). v passed validation; its secrets are
// encrypted here, and a mask sent as one is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.Monitor, error) {
	var row store.Monitor
	config, fields, err := s.seal(v.typ, v.config, "", nil)
	if err != nil {
		return row, err
	}
	if fields != nil {
		return row, &invalidError{fields: fields}
	}
	var token *string
	var hash []byte
	if _, pushed := s.pushed(v.typ); pushed {
		if token, hash, err = s.newPushToken(); err != nil {
			return row, err
		}
	}
	now := s.now()
	err = s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = q.CreateMonitor(ctx, store.CreateMonitorParams{
			Name:            v.name,
			Type:            v.typ,
			Config:          config,
			IntervalSeconds: v.interval,
			TimeoutSeconds:  v.timeout,
			Retries:         v.retries,
			Tags:            v.tags,
			PushToken:       token,
			PushTokenHash:   hash,
			Now:             now,
		})
		if err != nil {
			return err
		}
		err = q.CreateMonitorLocation(ctx, store.CreateMonitorLocationParams{
			MonitorID: row.ID, Location: LocationMaster, NextRunAt: s.firstRun(row, now),
		})
		if err != nil {
			return err
		}
		if err := linkChannels(ctx, q, row.ID, v.channelIDs, true); err != nil {
			return err
		}
		return notifyChanged(ctx, q, row.ID)
	})
	return row, err
}

// update applies in to a monitor. A validation problem is an *invalidError.
// Without a new config, the stored one is decrypted, so it is validated and
// sealed again like a config that was sent, also under a new type. A
// monitor that becomes a push monitor gets a push token and its first
// deadline; one that stops being one loses its token.
func (s *Service) update(ctx context.Context, id int64, in input) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		v := valuesFrom(old)
		if !present(in.Config) {
			if v.config, err = s.open(old.Type, old.Config); err != nil {
				return err
			}
		}
		v.apply(in)
		if fields := s.validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		config, fields, err := s.seal(v.typ, v.config, old.Type, old.Config)
		if err != nil {
			return err
		}
		if fields != nil {
			return &invalidError{fields: fields}
		}
		token, hash := old.PushToken, old.PushTokenHash
		_, pushedBefore := s.pushed(old.Type)
		_, pushed := s.pushed(v.typ)
		switch {
		case !pushed:
			token, hash = nil, nil
		case token == nil:
			if token, hash, err = s.newPushToken(); err != nil {
				return err
			}
		}
		row, err = q.UpdateMonitor(ctx, store.UpdateMonitorParams{
			ID:              id,
			Name:            v.name,
			Type:            v.typ,
			Config:          config,
			IntervalSeconds: v.interval,
			TimeoutSeconds:  v.timeout,
			Retries:         v.retries,
			Tags:            v.tags,
			PushToken:       token,
			PushTokenHash:   hash,
			Now:             now,
		})
		if err != nil {
			return err
		}
		if pushed && !pushedBefore {
			err = q.SetMonitorRuns(ctx, store.SetMonitorRunsParams{MonitorID: id, NextRunAt: s.firstRun(row, now)})
		} else {
			err = q.ShortenMonitorRuns(ctx, store.ShortenMonitorRunsParams{
				MonitorID: id, WaitSeconds: int32(min(s.wait(row)/time.Second, math.MaxInt32)), Now: now, //nolint:gosec // bounded by min
			})
		}
		if err != nil {
			return err
		}
		if err := linkChannels(ctx, q, id, v.channelIDs, false); err != nil {
			return err
		}
		return notifyChanged(ctx, q, id)
	})
	return row, err
}

// remove deletes a monitor with its locations, results and events.
func (s *Service) remove(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteMonitor(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return notifyChanged(ctx, q, id)
	})
}

// pause stops a monitor's checks and records the change. Pausing a paused
// monitor changes nothing.
func (s *Service) pause(ctx context.Context, id int64) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil || old.Paused {
			row = old
			return err
		}
		if row, err = q.PauseMonitor(ctx, store.PauseMonitorParams{ID: id, Now: now}); err != nil {
			return err
		}
		if err := recordChange(ctx, q, id, old.Status, StatusPaused, now, ""); err != nil {
			return err
		}
		return notifyChanged(ctx, q, id)
	})
	return row, err
}

// resume starts a paused monitor over: pending, with its locations reset
// and due at once (a push monitor at its first deadline). Resuming a
// running monitor changes nothing.
func (s *Service) resume(ctx context.Context, id int64) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil || !old.Paused {
			row = old
			return err
		}
		if row, err = q.ResumeMonitor(ctx, store.ResumeMonitorParams{ID: id, Now: now}); err != nil {
			return err
		}
		err = q.ResetMonitorLocations(ctx, store.ResetMonitorLocationsParams{MonitorID: id, NextRunAt: s.firstRun(row, now)})
		if err != nil {
			return err
		}
		if err := recordChange(ctx, q, id, StatusPaused, StatusPending, now, ""); err != nil {
			return err
		}
		return notifyChanged(ctx, q, id)
	})
	return row, err
}
