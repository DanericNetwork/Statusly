// Package monitor owns monitors: what to check, how often and from where.
// It serves the /api/monitors routes, the push route, /api/push/{token},
// and the /api/servers routes, which show each agent's server monitor as
// its server (servers.go).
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
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/state"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Monitor statuses. A monitor in a maintenance window in effect is
// maintenance: it is still checked, but makes no status changes or alerts.
// A degraded monitor has locations that are down, but not enough for its
// confirmation rule: it sends no alert.
const (
	StatusPending     = "pending"
	StatusUp          = "up"
	StatusDown        = "down"
	StatusDegraded    = "degraded"
	StatusPaused      = "paused"
	StatusMaintenance = "maintenance"
)

// LocationMaster is the location of checks this backend runs itself. An
// agent's location is its id in decimal (AgentLocation).
const LocationMaster = "master"

// AgentLocation is the location of the checks an agent runs.
func AgentLocation(agentID int64) string { return strconv.FormatInt(agentID, 10) }

// agentOf returns the agent a location names, or false for the master or
// anything that isn't an agent's id.
func agentOf(location string) (int64, bool) {
	id, err := strconv.ParseInt(location, 10, 64)
	if err != nil || id <= 0 || AgentLocation(id) != location {
		return 0, false
	}
	return id, true
}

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
	// MaxLocations bounds the locations one monitor runs from.
	MaxLocations = 10
	// DefaultConfirmation is the rule of a new monitor.
	DefaultConfirmation = state.Quorum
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
	// testPickup is how long an agent has to take a test (AgentTestPickup;
	// tests shorten it).
	testPickup time.Duration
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
		testPickup:    AgentTestPickup,
	}
}

// Monitor is a monitor as the API returns it. Intervals and timeouts are in
// seconds. Secrets in Config are masked. A push monitor has its push token
// and the URL to call with it. ChannelIDs are the notification channels
// its alerts go to. Locations are where it runs from (LocationMaster or an
// agent's id), master first; Confirmation is the rule that derives its
// status from theirs. PublicURL is the address status pages show for it
// instead of the one it checks (see PublicURL), or nil.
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
	Locations       []string        `json:"locations"`
	Confirmation    string          `json:"confirmation"`
	PublicURL       *string         `json:"public_url"`
	PushToken       string          `json:"push_token,omitempty"`
	PushURL         string          `json:"push_url,omitempty"`
	// HostOfAgent is the agent whose host this monitor checks from outside,
	// or nil. The agent's settings own such a monitor: the routes here
	// refuse to change it.
	HostOfAgent *int64 `json:"host_of_agent"`
}

func (s *Service) monitorFrom(row store.Monitor, channelIDs []int64, locations []string) Monitor {
	tags := row.Tags
	if tags == nil {
		tags = []string{}
	}
	if channelIDs == nil {
		channelIDs = []int64{}
	}
	if locations == nil {
		locations = []string{}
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
		Locations:       locations,
		Confirmation:    row.Confirmation,
		PublicURL:       row.PublicUrl,
		HostOfAgent:     row.HostOfAgent,
	}
	if row.PushToken != nil {
		m.PushToken, m.PushURL = s.pushURL(row.ID, *row.PushToken)
	}
	return m
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST); a new monitor without channel_ids
// gets the default notification channels, one without locations runs on
// the master, and one without confirmation gets DefaultConfirmation. An
// empty public_url removes the monitor's own.
type input struct {
	Name            *string         `json:"name"`
	Type            *string         `json:"type"`
	Config          json.RawMessage `json:"config"`
	IntervalSeconds *int32          `json:"interval_seconds"`
	TimeoutSeconds  *int32          `json:"timeout_seconds"`
	Retries         *int32          `json:"retries"`
	Tags            *[]string       `json:"tags"`
	ChannelIDs      *[]int64        `json:"channel_ids"`
	Locations       *[]string       `json:"locations"`
	Confirmation    *string         `json:"confirmation"`
	PublicURL       *string         `json:"public_url"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in.Name == nil && in.Type == nil && !present(in.Config) && in.IntervalSeconds == nil &&
		in.TimeoutSeconds == nil && in.Retries == nil && in.Tags == nil && in.ChannelIDs == nil &&
		in.Locations == nil && in.Confirmation == nil && in.PublicURL == nil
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
	// locations are where the monitor runs from: LocationMaster or
	// agents' ids. Whether the agents exist is checked in the write's
	// transaction.
	locations []string
	// confirmation is the rule that derives the monitor's status from its
	// locations'.
	confirmation state.Rule
	// publicURL is the address status pages show, or "" for the one an
	// http monitor checks.
	publicURL string
	// channelIDs are the channels to link, or nil to keep the links (an
	// update) or take the default channels (a new monitor). The links
	// live in their own table, so valuesFrom leaves this nil.
	channelIDs *[]int64
}

func defaults() values {
	return values{
		config: json.RawMessage("{}"), interval: DefaultInterval, timeout: DefaultTimeout, tags: []string{},
		locations: []string{LocationMaster}, confirmation: DefaultConfirmation,
	}
}

// valuesFrom returns a stored monitor's values; locations are where it
// runs from.
func valuesFrom(row store.Monitor, locations []string) values {
	return values{
		name:     row.Name,
		typ:      row.Type,
		config:   row.Config,
		interval: row.IntervalSeconds,
		timeout:  row.TimeoutSeconds,
		retries:  row.Retries,
		tags:     row.Tags,

		locations:    locations,
		confirmation: state.Rule(row.Confirmation),
		publicURL:    deref(row.PublicUrl),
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
	if in.Locations != nil {
		v.locations = cleanLocations(*in.Locations)
	}
	if in.Confirmation != nil {
		v.confirmation = state.Rule(strings.TrimSpace(*in.Confirmation))
	}
	if in.PublicURL != nil {
		v.publicURL = strings.TrimSpace(*in.PublicURL)
	}
}

// cleanLocations trims the locations and drops empty ones and repeats,
// and puts them in the order they are listed in: master first, then the
// agents by id.
func cleanLocations(locations []string) []string {
	out := cleanTags(locations)
	slices.SortStableFunc(out, compareLocations)
	return out
}

// compareLocations orders locations as the queries do: master first, then
// the agents by id, and anything else (refused by validate) last.
func compareLocations(a, b string) int {
	rank := func(l string) (int, int64) {
		if l == LocationMaster {
			return 0, 0
		}
		if id, ok := agentOf(l); ok {
			return 1, id
		}
		return 2, 0
	}
	ra, ia := rank(a)
	rb, ib := rank(b)
	if ra != rb {
		return ra - rb
	}
	if ia != ib {
		if ia < ib {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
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
	if msg := s.checkLocations(v.typ, v.locations); msg != "" {
		fields["locations"] = msg
	}
	if !v.confirmation.Valid() {
		fields["confirmation"] = "Choose any, quorum or all."
	}
	if msg := checkPublicURL(v.publicURL); msg != "" {
		fields["public_url"] = msg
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

// checkLocations returns what is wrong with the locations of a monitor of
// type typ, or "".
func (s *Service) checkLocations(typ string, locations []string) string {
	agents := 0
	for _, l := range locations {
		if _, isAgent := agentOf(l); isAgent {
			agents++
		} else if l != LocationMaster {
			return "This agent doesn't exist."
		}
	}
	_, pushed := s.pushed(typ)
	switch {
	case len(locations) == 0:
		return "Choose where the monitor runs from."
	case len(locations) > MaxLocations:
		return "Use at most " + strconv.Itoa(MaxLocations) + " locations."
	case pushed && agents > 0:
		// A push arrives at the master, and the master notices a missed
		// one, so a push monitor can only run there.
		return "Push monitors run on this server."
	case s.agentOnly(typ) && (agents == 0 || len(locations) > 1):
		return "Choose one agent: this monitor type checks the server it runs on."
	}
	return ""
}

func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

// onePerAgent reports whether typ checks a whole host (check.OnePerAgent),
// so an agent runs at most one monitor of it.
func (s *Service) onePerAgent(typ string) bool {
	c, ok := s.checks.Lookup(typ)
	if !ok {
		return false
	}
	_, ok = c.(check.OnePerAgent)
	return ok
}

// checkOnePerAgent checks, in q's transaction, that a monitor of type typ
// may run at locations: an agent runs at most one monitor of a
// check.OnePerAgent type, since it describes the whole host. Monitor id,
// if it is stored, doesn't count against itself. Every write that puts
// such a monitor at a location takes the location's lock first, so two of
// them can't both find it free. A taken location is an *invalidError.
func (s *Service) checkOnePerAgent(ctx context.Context, q *store.Queries, typ string, locations []string, id int64) error {
	if !s.onePerAgent(typ) {
		return nil
	}
	for _, location := range locations {
		if _, isAgent := agentOf(location); !isAgent {
			continue
		}
		if err := q.LockOnePerAgentLocation(ctx, location); err != nil {
			return err
		}
		types, err := q.ListLocationMonitorTypes(ctx, store.ListLocationMonitorTypesParams{Location: location, ExceptID: id})
		if err != nil {
			return err
		}
		if slices.Contains(types, typ) {
			return &invalidError{fields: map[string]string{"locations": "This agent already has a monitor of this type."}}
		}
	}
	return nil
}

// errNotFound means the monitor in the URL doesn't exist.
var errNotFound = errors.New("monitor: not found")

// errHostMonitor refuses a change to a monitor that checks an agent's
// host through the monitor routes: the agent's settings own it.
var errHostMonitor = errors.New("monitor: the agent's settings own this monitor")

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

// notifyChanged wakes the check engine once the transaction commits, and
// the long polls of the agents the monitor runs from. Call it while the
// monitor's locations are stored: before deleting them, and again after
// moving the monitor, so the agent it left hears it too.
func notifyChanged(ctx context.Context, q *store.Queries, id int64) error {
	if err := q.NotifyMonitorsChanged(ctx, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	return q.NotifyAgentConfigChanged(ctx, id)
}

// lockLocations checks, in q's transaction, that the agent locations name
// agents, and keeps the agents from being revoked until the transaction
// ends. An unknown agent is an *invalidError.
func lockLocations(ctx context.Context, q *store.Queries, locations []string) error {
	for _, location := range locations {
		id, ok := agentOf(location)
		if !ok {
			continue
		}
		_, err := q.LockAgentKey(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &invalidError{fields: map[string]string{"locations": "This agent doesn't exist."}}
		}
		if err != nil {
			return err
		}
	}
	return nil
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

// create stores a new monitor with its locations, each due at once (a
// push monitor at its first deadline). v passed validation; its secrets are
// encrypted here, and a mask sent as one is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = s.createIn(ctx, q, v, now)
		return err
	})
	return row, err
}

// createIn is create in q's transaction.
func (s *Service) createIn(ctx context.Context, q *store.Queries, v values, now time.Time) (store.Monitor, error) {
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
	err = func() error {
		if err := lockLocations(ctx, q, v.locations); err != nil {
			return err
		}
		if err := s.checkOnePerAgent(ctx, q, v.typ, v.locations, 0); err != nil {
			return err
		}
		var err error
		row, err = q.CreateMonitor(ctx, store.CreateMonitorParams{
			Name:            v.name,
			Type:            v.typ,
			Config:          config,
			IntervalSeconds: v.interval,
			TimeoutSeconds:  v.timeout,
			Retries:         v.retries,
			Tags:            v.tags,
			Confirmation:    string(v.confirmation),
			PublicUrl:       nullable(v.publicURL),
			PushToken:       token,
			PushTokenHash:   hash,
			Now:             now,
		})
		if err != nil {
			return err
		}
		for _, location := range v.locations {
			err = q.CreateMonitorLocation(ctx, store.CreateMonitorLocationParams{
				MonitorID: row.ID, Location: location, NextRunAt: s.firstRun(row, now),
			})
			if err != nil {
				return err
			}
		}
		if err := linkChannels(ctx, q, row.ID, v.channelIDs, true); err != nil {
			return err
		}
		return notifyChanged(ctx, q, row.ID)
	}()
	return row, err
}

// update applies in to a monitor. A validation problem is an *invalidError.
// Without a new config, the stored one is decrypted, so it is validated and
// sealed again like a config that was sent, also under a new type. A
// monitor that becomes a push monitor gets a push token and its first
// deadline; one that stops being one loses its token. A location added
// starts over there, like a resumed monitor; a location removed stops
// being checked, and its results stay. A change of locations or rule
// derives the monitor's status again.
func (s *Service) update(ctx context.Context, id int64, in input) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if old.HostOfAgent != nil {
			return errHostMonitor
		}
		row, err = s.updateIn(ctx, q, old, in, now)
		return err
	})
	return row, err
}

// updateIn is update of the locked monitor old, in q's transaction.
func (s *Service) updateIn(ctx context.Context, q *store.Queries, old store.Monitor, in input, now time.Time) (store.Monitor, error) {
	var row store.Monitor
	id := old.ID
	err := func() error {
		locations, err := q.ListMonitorLocations(ctx, id)
		if err != nil {
			return err
		}
		v := valuesFrom(old, locations)
		if !present(in.Config) {
			if v.config, err = s.open(old.Type, old.Config); err != nil {
				return err
			}
		}
		v.apply(in)
		if fields := s.validate(v); fields != nil {
			return &invalidError{fields: fields}
		}
		moved := !slices.Equal(v.locations, locations)
		if v.typ != old.Type || moved {
			if err := s.checkOnePerAgent(ctx, q, v.typ, v.locations, id); err != nil {
				return err
			}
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
			Confirmation:    string(v.confirmation),
			PublicUrl:       nullable(v.publicURL),
			PushToken:       token,
			PushTokenHash:   hash,
			Now:             now,
		})
		if err != nil {
			return err
		}
		if moved {
			if err := s.setLocations(ctx, q, row, locations, v.locations, now); err != nil {
				return err
			}
		}
		if (moved || row.Confirmation != old.Confirmation) && !row.Paused && row.Status != StatusMaintenance {
			if err := settle(ctx, q, row, now, "", nil); err != nil {
				return err
			}
			if row, err = q.GetMonitor(ctx, id); err != nil { // with the status that left
				return err
			}
		}
		switch {
		case pushed && !pushedBefore:
			err = q.SetMonitorRuns(ctx, store.SetMonitorRunsParams{MonitorID: id, NextRunAt: s.firstRun(row, now)})
		default:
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
	}()
	return row, err
}

// setLocations changes where a locked monitor runs from, in q's
// transaction, from the locations from to those in to. A location added is
// pending, with no failed checks counted, and due at once (a push monitor
// at its first deadline); a location removed stops being checked, and its
// results stay. The agents the monitor leaves hear about it. The caller
// derives the monitor's status again.
func (s *Service) setLocations(ctx context.Context, q *store.Queries, m store.Monitor, from, to []string, now time.Time) error {
	if err := lockLocations(ctx, q, to); err != nil {
		return err
	}
	// While the locations it leaves are still stored.
	if err := q.NotifyAgentConfigChanged(ctx, m.ID); err != nil {
		return err
	}
	for _, location := range from {
		if slices.Contains(to, location) {
			continue
		}
		if err := q.DeleteMonitorLocation(ctx, store.DeleteMonitorLocationParams{MonitorID: m.ID, Location: location}); err != nil {
			return err
		}
	}
	for _, location := range to {
		if slices.Contains(from, location) {
			continue
		}
		err := q.CreateMonitorLocation(ctx, store.CreateMonitorLocationParams{MonitorID: m.ID, Location: location, NextRunAt: s.firstRun(m, now)})
		if err != nil {
			return err
		}
	}
	return nil
}

// remove deletes a monitor with its locations, results and events.
func (s *Service) remove(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		m, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if m.HostOfAgent != nil {
			return errHostMonitor
		}
		// Before the delete, while the agent it ran on can still be found.
		if err := notifyChanged(ctx, q, id); err != nil {
			return err
		}
		n, err := q.DeleteMonitor(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return nil
	})
}

// pause stops a monitor's checks and records the change. Pausing a paused
// monitor changes nothing.
func (s *Service) pause(ctx context.Context, id int64) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err == nil && old.HostOfAgent != nil {
			return errHostMonitor
		}
		if err != nil {
			return err
		}
		row, err = s.pauseIn(ctx, q, old, now)
		return err
	})
	return row, err
}

// pauseIn is pause of the locked monitor old, in q's transaction.
func (s *Service) pauseIn(ctx context.Context, q *store.Queries, old store.Monitor, now time.Time) (store.Monitor, error) {
	if old.Paused {
		return old, nil
	}
	row, err := q.PauseMonitor(ctx, store.PauseMonitorParams{ID: old.ID, Now: now})
	if err != nil {
		return row, err
	}
	if err := recordChange(ctx, q, old.ID, old.Status, StatusPaused, now, ""); err != nil {
		return row, err
	}
	return row, notifyChanged(ctx, q, old.ID)
}

// resume starts a paused monitor over: pending, with its locations reset
// and due at once (a push monitor at its first deadline). Resuming a
// running monitor changes nothing.
func (s *Service) resume(ctx context.Context, id int64) (store.Monitor, error) {
	var row store.Monitor
	now := s.now()
	err := s.inTx(ctx, func(q *store.Queries) error {
		old, err := lock(ctx, q, id)
		if err == nil && old.HostOfAgent != nil {
			return errHostMonitor
		}
		if err != nil {
			return err
		}
		row, err = s.resumeIn(ctx, q, old, now)
		return err
	})
	return row, err
}

// resumeIn is resume of the locked monitor old, in q's transaction.
func (s *Service) resumeIn(ctx context.Context, q *store.Queries, old store.Monitor, now time.Time) (store.Monitor, error) {
	if !old.Paused {
		return old, nil
	}
	row, err := q.ResumeMonitor(ctx, store.ResumeMonitorParams{ID: old.ID, Now: now})
	if err != nil {
		return row, err
	}
	err = q.ResetMonitorLocations(ctx, store.ResetMonitorLocationsParams{MonitorID: old.ID, NextRunAt: s.firstRun(row, now)})
	if err != nil {
		return row, err
	}
	if err := recordChange(ctx, q, old.ID, StatusPaused, StatusPending, now, ""); err != nil {
		return row, err
	}
	return row, notifyChanged(ctx, q, old.ID)
}
