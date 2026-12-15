// Package agents is the master's registry of agents: other servers that
// run checks for this one. Admins add, rename and revoke them under
// /api/admin/agents; an agent enrolls itself at /api/agent/v1/enroll by
// trading a one-time enrollment token for a long-lived credential, and
// calls the other /api/agent/v1 routes with that credential as a bearer
// token (see RequireAgent): it fetches the monitors it runs and sends their
// results back (sync.go). The master never connects to an agent, so an
// agent can sit behind NAT.
//
// Only the SHA-256 of a token or a credential is stored. The API shows an
// enrollment token once, when it is made, and a credential only to the
// agent that enrolled; members see neither.
package agents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Limits.
const (
	MaxNameLength = 100
	// MaxLocalAlertChannels bounds local_alert_channel_ids.
	MaxLocalAlertChannels = 50
	// maxReported bounds each of version, hostname, os and arch as an
	// agent reports them; longer values are cut.
	maxReported = 100
	// EnrollmentTTL is how long an enrollment token is valid.
	EnrollmentTTL = 24 * time.Hour
)

// Statuses of an agent. An agent is pending until it enrolls.
const (
	StatusPending = "pending"
	StatusOnline  = "online"
	StatusOffline = "offline"
)

// Config is what the Service needs from the rest of the backend.
type Config struct {
	// PublicURL is the site's public URL, the master URL an agent
	// enrolls with.
	PublicURL func() string
	// Monitors serves the agents' monitors and records their results.
	Monitors *monitor.Service
	// Maintenance gives an agent the windows that cover its monitors.
	Maintenance WindowSource
	// LocalAlerts gives an agent with local alerts what it needs to send
	// them.
	LocalAlerts LocalAlertSources
	// Identity is the instance identity, which agents keep to follow a
	// move. Nil leaves it out.
	Identity IdentitySource
	// Builtin configures the built-in agent; a zero value has none.
	Builtin Builtin
	Logger  *slog.Logger
}

// Service serves the admin and agent routes.
type Service struct {
	pool      *pgxpool.Pool
	q         *store.Queries
	publicURL func() string
	monitors  *monitor.Service
	// windows is nil in tests that don't need it: no windows. local.Channels
	// nil turns local alerts off.
	windows WindowSource
	local   LocalAlertSources
	ident   IdentitySource
	builtin Builtin
	log     *slog.Logger
	now     func() time.Time
	// enrollByIP limits enrollment attempts per client IP, so enrollment
	// tokens can't be guessed at speed.
	enrollByIP *ratelimit.Limiter
	// configs fires when an agent's config may have changed, to answer
	// the long polls of GET /api/agent/v1/config.
	configs *watch
	// tests fires when a test may have been queued for an agent, to answer
	// the long polls of GET /api/agent/v1/tests.
	tests *watch
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, cfg Config) *Service {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	publicURL := cfg.PublicURL
	if publicURL == nil {
		publicURL = func() string { return "" }
	}
	return &Service{
		pool:       pool,
		q:          store.New(pool),
		publicURL:  publicURL,
		monitors:   cfg.Monitors,
		windows:    cfg.Maintenance,
		local:      cfg.LocalAlerts,
		ident:      cfg.Identity,
		builtin:    cfg.Builtin,
		log:        logger,
		now:        time.Now,
		enrollByIP: ratelimit.New(6*time.Second, 10),
		configs:    newWatch(),
		tests:      newWatch(),
	}
}

// Agent is an agent as the admin API returns it. It never carries the
// credential or the enrollment token, only when an open token expires.
type Agent struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// Builtin marks the agent that runs next to the master, which the
	// master enrolls itself.
	Builtin              bool        `json:"builtin"`
	EnrolledAt           *time.Time  `json:"enrolled_at"`
	LastSeenAt           *time.Time  `json:"last_seen_at"`
	Version              string      `json:"version"`
	Hostname             string      `json:"hostname"`
	OS                   string      `json:"os"`
	Arch                 string      `json:"arch"`
	LastIP               *netip.Addr `json:"last_ip"`
	AllowLocalAlerts     bool        `json:"allow_local_alerts"`
	LocalAlertChannelIDs []int64     `json:"local_alert_channel_ids"`
	EnrollmentExpiresAt  *time.Time  `json:"enrollment_expires_at"`
	CreatedAt            time.Time   `json:"created_at"`
	UpdatedAt            time.Time   `json:"updated_at"`
	// HostCheck is how the agent's host is checked from outside, or nil
	// when it isn't ("publicly reachable" is off).
	HostCheck *HostCheck `json:"host_check"`
	// HostProbe is what that check saw since the agent went offline:
	// "pending", "reachable", "unreachable", "unknown", or "" while the
	// agent is online or has no check.
	HostProbe string `json:"host_probe"`
	// MovedToldAt is when this (old) master told the agent where the
	// master moved, nil before.
	MovedToldAt *time.Time `json:"moved_told_at"`
	// Reconnected says whether the agent called this server since an
	// export was restored on it; nil when it wasn't restored in the last
	// 30 days, or the agent isn't enrolled.
	Reconnected *bool `json:"reconnected"`
}

func agentFrom(row store.Agent, host *HostCheck) Agent {
	ids := row.LocalAlertChannelIds
	if ids == nil {
		ids = []int64{}
	}
	return Agent{
		ID:                   row.ID,
		Name:                 row.Name,
		Status:               row.Status,
		Builtin:              row.Builtin,
		EnrolledAt:           row.EnrolledAt,
		LastSeenAt:           row.LastSeenAt,
		Version:              row.Version,
		Hostname:             row.Hostname,
		OS:                   row.Os,
		Arch:                 row.Arch,
		LastIP:               row.LastIp,
		AllowLocalAlerts:     row.AllowLocalAlerts,
		LocalAlertChannelIDs: ids,
		EnrollmentExpiresAt:  row.EnrollmentExpiresAt,
		CreatedAt:            row.CreatedAt,
		UpdatedAt:            row.UpdatedAt,
		HostCheck:            host,
		HostProbe:            row.HostProbe,
		MovedToldAt:          row.MovedToldAt,
	}
}

// Enrollment is a new enrollment token, shown once, with the master URL
// the agent enrolls with.
type Enrollment struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	MasterURL string    `json:"master_url"`
}

var (
	errNotFound  = errors.New("agents: no such agent")
	errNameTaken = errors.New("agents: the name is taken")
)

// invalidError carries validation problems per field.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return fmt.Sprintf("agents: invalid fields %v", e.fields) }

// newSecret returns a random token and its SHA-256. rand.Text has 128 bits
// of randomness, so the hash needs no salt or slow hashing.
func newSecret() (token string, hash []byte) {
	token = rand.Text()
	return token, secretHash(token)
}

func secretHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// checkName trims a name and checks its length.
func checkName(name string) (string, string) {
	name = strings.TrimSpace(name)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return name, "Enter a name."
	case n > MaxNameLength:
		return name, "Use at most " + strconv.Itoa(MaxNameLength) + " characters."
	}
	return name, ""
}

// create adds a pending agent with an open enrollment token.
func (s *Service) create(ctx context.Context, name string) (store.Agent, Enrollment, error) {
	name, problem := checkName(name)
	if problem != "" {
		return store.Agent{}, Enrollment{}, &invalidError{fields: map[string]string{"name": problem}}
	}
	now := s.now()
	token, hash := newSecret()
	row, err := s.q.CreateAgent(ctx, store.CreateAgentParams{Name: name, TokenHash: hash, ExpiresAt: now.Add(EnrollmentTTL), Now: now})
	if err != nil {
		return row, Enrollment{}, nameTaken(err)
	}
	return row, s.enrollment(token, row), nil
}

// newEnrollmentToken replaces an agent's open enrollment token. The
// master hands the built-in agent its tokens itself.
func (s *Service) newEnrollmentToken(ctx context.Context, id int64) (store.Agent, Enrollment, error) {
	cur, err := s.q.GetAgent(ctx, id)
	if err != nil {
		return cur, Enrollment{}, notFound(err)
	}
	if cur.Builtin {
		return cur, Enrollment{}, &errBuiltin{msg: "The master enrolls its built-in agent itself."}
	}
	now := s.now()
	token, hash := newSecret()
	row, err := s.q.SetAgentEnrollmentToken(ctx, store.SetAgentEnrollmentTokenParams{ID: id, TokenHash: hash, ExpiresAt: now.Add(EnrollmentTTL), Now: now})
	if err != nil {
		return row, Enrollment{}, notFound(err)
	}
	return row, s.enrollment(token, row), nil
}

func (s *Service) enrollment(token string, row store.Agent) Enrollment {
	return Enrollment{Token: token, ExpiresAt: *row.EnrollmentExpiresAt, MasterURL: strings.TrimRight(s.publicURL(), "/")}
}

// change is a PATCH body. A missing field stays as it is.
type change struct {
	Name                 *string  `json:"name"`
	AllowLocalAlerts     *bool    `json:"allow_local_alerts"`
	LocalAlertChannelIDs *[]int64 `json:"local_alert_channel_ids"`
	// HostCheck turns the check of the agent's host on or changes it (an
	// object, see hostCheckInput), or turns it off (null).
	HostCheck json.RawMessage `json:"host_check"`
}

func (c change) empty() bool {
	return c.Name == nil && c.AllowLocalAlerts == nil && c.LocalAlertChannelIDs == nil && len(c.HostCheck) == 0
}

// update applies c to an agent. Channel ids are deduplicated and sorted,
// and must name existing notification channels; those channels are locked
// until the change commits, so none can be deleted halfway.
func (s *Service) update(ctx context.Context, id int64, c change) (store.Agent, error) {
	var row store.Agent
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetAgentForUpdate(ctx, id)
		if err != nil {
			return notFound(err)
		}
		p := store.UpdateAgentParams{
			ID:                   id,
			Name:                 cur.Name,
			AllowLocalAlerts:     cur.AllowLocalAlerts,
			LocalAlertChannelIds: cur.LocalAlertChannelIds,
			Now:                  s.now(),
		}
		fields := map[string]string{}
		if c.Name != nil {
			var problem string
			if p.Name, problem = checkName(*c.Name); problem != "" {
				fields["name"] = problem
			}
		}
		if c.AllowLocalAlerts != nil {
			p.AllowLocalAlerts = *c.AllowLocalAlerts
			if p.AllowLocalAlerts && cur.Builtin {
				// They are for a master that can't be reached, and this
				// agent goes down with it.
				fields["allow_local_alerts"] = "The built-in agent runs on the master's server, so it can't alert while the master is down."
			}
		}
		if c.LocalAlertChannelIDs != nil {
			ids, problem, err := checkChannels(ctx, q, *c.LocalAlertChannelIDs)
			if err != nil {
				return err
			}
			if problem != "" {
				fields["local_alert_channel_ids"] = problem
			}
			p.LocalAlertChannelIds = ids
		}
		if len(fields) > 0 {
			return &invalidError{fields: fields}
		}
		if p.LocalAlertChannelIds == nil {
			p.LocalAlertChannelIds = []int64{}
		}
		if row, err = q.UpdateAgent(ctx, p); err != nil {
			return nameTaken(err)
		}
		if len(c.HostCheck) > 0 {
			if err := s.setHostCheck(ctx, q, cur, row.Name, c.HostCheck); err != nil {
				return err
			}
		} else if row.Name != cur.Name {
			if err := s.monitors.RenameHostMonitor(ctx, q, id, row.Name, p.Now); err != nil {
				return err
			}
		}
		if cur.AllowLocalAlerts == row.AllowLocalAlerts && slices.Equal(cur.LocalAlertChannelIds, row.LocalAlertChannelIds) {
			return nil
		}
		// Wake the agent's long poll, so turning local alerts off removes
		// its copy of the secrets at once.
		return q.NotifyAgentLocalAlertsChanged(ctx, id)
	})
	return row, err
}

// checkChannels deduplicates and sorts ids and checks that each names a
// notification channel. It returns a problem for the field, if any.
func checkChannels(ctx context.Context, q *store.Queries, ids []int64) ([]int64, string, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > MaxLocalAlertChannels {
		return ids, "Choose at most " + strconv.Itoa(MaxLocalAlertChannels) + " channels.", nil
	}
	if len(ids) == 0 {
		return ids, "", nil
	}
	found, err := q.LockNotificationChannels(ctx, ids)
	if err != nil {
		return nil, "", fmt.Errorf("lock channels: %w", err)
	}
	if len(found) != len(ids) {
		return ids, "One of these channels doesn't exist.", nil
	}
	return ids, "", nil
}

// remove deletes an agent, which revokes it: its credential finds no row
// any more, so its next request gets 401. Its monitors move to the master
// in the same transaction, so they go on being checked. Removing the
// built-in agent is remembered, so the master doesn't make it again.
func (s *Service) remove(ctx context.Context, id int64) error {
	builtin := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if s.builtin.Dir != "" {
			// Before the agent, as ensureBuiltin takes them, so it can't
			// hand out a token meanwhile.
			if err := q.LockBuiltinAgent(ctx); err != nil {
				return fmt.Errorf("lock the built-in agent: %w", err)
			}
		}
		// The agent first, so no monitor can be assigned to it meanwhile.
		cur, err := q.GetAgentForUpdate(ctx, id)
		if err != nil {
			return notFound(err)
		}
		if err := monitor.MoveAgentMonitors(ctx, q, id, s.now(), revokedMessage); err != nil {
			return fmt.Errorf("move monitors: %w", err)
		}
		if cur.Builtin {
			builtin = true
			if err := q.MarkBuiltinAgentRemoved(ctx, s.now()); err != nil {
				return fmt.Errorf("remember the removal: %w", err)
			}
		}
		_, err = q.DeleteAgent(ctx, id)
		return err
	})
	if err == nil && builtin && s.builtin.Dir != "" {
		if err := agent.RemoveBuiltinToken(s.builtin.Dir); err != nil {
			s.log.WarnContext(ctx, "removing the built-in agent's enrollment token failed", "error", err)
		}
	}
	return err
}

// errBadToken means an enrollment token is unknown, used or expired.
var errBadToken = errors.New("agents: the enrollment token is unknown, used or expired")

// enroll trades an enrollment token for a new credential.
func (s *Service) enroll(ctx context.Context, token string, rep agentapi.Report, ip *netip.Addr) (agentapi.Agent, string, error) {
	credential, hash := newSecret()
	var agent agentapi.Agent
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		now := s.now()
		row, err := q.EnrollAgent(ctx, store.EnrollAgentParams{
			CredentialHash: hash,
			Now:            now,
			Version:        reported(rep.Version),
			Hostname:       reported(rep.Hostname),
			Os:             reported(rep.OS),
			Arch:           reported(rep.Arch),
			LastIp:         ip,
			TokenHash:      secretHash(token),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errBadToken
		}
		if err != nil {
			return fmt.Errorf("enroll: %w", err)
		}
		agent = agentapi.Agent{ID: row.ID, Name: row.Name}
		return s.changed(ctx, q, agent, row.PreviousStatus, StatusOnline, now, spell{since: row.PreviousOfflineSince, hostProbe: row.PreviousHostProbe})
	})
	if err != nil {
		return agentapi.Agent{}, "", err
	}
	return agent, credential, nil
}

// reported cleans up a value an agent reports: valid UTF-8 without control
// characters, trimmed and cut to maxReported characters.
func reported(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxReported {
		s = string([]rune(s)[:maxReported])
	}
	return s
}

// notFound turns "no rows" into errNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	return err
}

// nameTaken turns a unique violation on the name into errNameTaken.
func nameTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "agents_name" {
		return errNameTaken
	}
	return err
}
