// Package notification owns the notification channels and the outbox that
// sends alerts to them. It serves the /api/notifications routes.
//
// A channel is a type from internal/notify (such as a webhook) with its
// config; secrets in the config are stored encrypted and the API shows only
// masks. A monitor links to channels (internal/monitor sets the links), and
// when its status changes the monitor package calls QueueMonitorEvent in
// the same transaction: one outbox row per linked, enabled channel. The
// outbox worker sends them in the background, retries a failure with a
// growing backoff, and gives up after MaxAttempts tries.
//
// The instance is shared: every signed-in user sees and changes every
// channel, as with monitors, so the handlers check no ownership.
package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// MaxNameLength bounds a channel's name.
const MaxNameLength = 100

// SecretContext prefixes the encryption context of a channel's secrets, so
// a ciphertext only decrypts as the setting it was made for.
const SecretContext = "notification_channel:"

// Config is what the service reads from the site's settings, each time it
// renders a message, so a change applies at once.
type Config struct {
	SiteName  func() string
	Language  func() string
	PublicURL func() string
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Service serves the channel routes and runs the outbox.
type Service struct {
	pool      *pgxpool.Pool
	q         *store.Queries
	notifiers *notify.Registry
	box       *crypt.Box
	cfg       Config
	log       *slog.Logger
	now       func() time.Time
}

// New returns a Service backed by pool. notifiers holds the channel types;
// box encrypts the secrets in their configs.
func New(pool *pgxpool.Pool, notifiers *notify.Registry, box *crypt.Box, cfg Config) *Service {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool: pool, q: store.New(pool), notifiers: notifiers, box: box, cfg: cfg,
		log: logger.With("area", "notification"), now: time.Now,
	}
}

// site is what rendering a message needs, as the settings say now.
func (s *Service) site() notify.Site {
	return notify.Site{Name: s.cfg.SiteName(), Language: s.cfg.Language(), PublicURL: s.cfg.PublicURL()}
}

// Channel is a channel as the API returns it. Secrets in Config are masked.
type Channel struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Config    json.RawMessage `json:"config"`
	IsDefault bool            `json:"is_default"`
	Enabled   bool            `json:"enabled"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func (s *Service) channelFrom(row store.NotificationChannel) Channel {
	return Channel{
		ID:        row.ID,
		Name:      row.Name,
		Type:      row.Type,
		Config:    s.masked(row.Type, row.Config),
		IsDefault: row.IsDefault,
		Enabled:   row.Enabled,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}

// input is a POST or PATCH body. A missing field keeps its current value
// (PATCH) or gets its default (POST).
type input struct {
	Name      *string         `json:"name"`
	Type      *string         `json:"type"`
	Config    json.RawMessage `json:"config"`
	IsDefault *bool           `json:"is_default"`
	Enabled   *bool           `json:"enabled"`
}

// empty reports whether in changes nothing.
func (in input) empty() bool {
	return in.Name == nil && in.Type == nil && !present(in.Config) && in.IsDefault == nil && in.Enabled == nil
}

// present reports whether a JSON field was sent with a value other than null.
func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// values are a channel's editable settings.
type values struct {
	name      string
	typ       string
	config    json.RawMessage
	isDefault bool
	enabled   bool
}

func defaults() values {
	return values{config: json.RawMessage("{}"), enabled: true}
}

func valuesFrom(row store.NotificationChannel) values {
	return values{name: row.Name, typ: row.Type, config: row.Config, isDefault: row.IsDefault, enabled: row.Enabled}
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
	if in.IsDefault != nil {
		v.isDefault = *in.IsDefault
	}
	if in.Enabled != nil {
		v.enabled = *in.Enabled
	}
}

// validate returns what is wrong with v per field, or nil.
func (s *Service) validate(v values) map[string]string {
	fields := map[string]string{}
	switch n := utf8.RuneCountInString(v.name); {
	case n == 0:
		fields["name"] = "Enter a name."
	case n > MaxNameLength:
		fields["name"] = "Use at most " + strconv.Itoa(MaxNameLength) + " characters."
	}
	for k, msg := range s.validateConfig(v.typ, v.config) {
		fields[k] = msg
	}
	if len(fields) == 0 {
		return nil
	}
	return fields
}

// validateConfig checks a type and its config. Config problems come from
// the type's own notifier, under "config.<setting>", or under "config"
// when they are about the config as a whole.
func (s *Service) validateConfig(typ string, config json.RawMessage) map[string]string {
	n, known := s.notifiers.Lookup(typ)
	switch {
	case typ == "":
		return map[string]string{"type": "Choose a channel type."}
	case !known:
		return map[string]string{"type": "This channel type doesn't exist."}
	case !isObject(config):
		return map[string]string{"config": "Send the settings as a JSON object."}
	}
	err := n.Validate(config)
	if fe, ok := errors.AsType[check.FieldErrors](err); ok {
		fields := map[string]string{}
		for k, msg := range fe {
			fields["config."+k] = msg
		}
		return fields
	}
	if err != nil {
		return map[string]string{"config": err.Error()}
	}
	return nil
}

func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

// unavailable refuses a type that can't be used yet, such as email before
// the SMTP settings are filled in, for a new channel or one that changes
// to it. An existing channel keeps its type, and its sends fail until the
// type is available again.
func (s *Service) unavailable(typ string) map[string]string {
	n, ok := s.notifiers.Lookup(typ)
	if !ok {
		return nil // validate reports an unknown type
	}
	if err := notify.Available(n); err != nil {
		return map[string]string{"type": sentence(err.Error())}
	}
	return nil
}

// sentence turns an error's text, such as "email is not set up", into a
// field message: a capital first letter and a full stop.
func sentence(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[size:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// secrets returns the secret settings of a type's config.
func (s *Service) secrets(typ string) crypt.ConfigSecrets {
	var paths []string
	if n, ok := s.notifiers.Lookup(typ); ok {
		if h, ok := n.(notify.SecretHolder); ok {
			paths = h.Secrets()
		}
	}
	return crypt.ConfigSecrets{Box: s.box, Context: SecretContext, Paths: paths}
}

// resolve completes a config that was sent with the secrets it leaves out,
// decrypted from prev, the stored config it replaces when that is of the
// same type, so validation sees what a save would keep: a type may require
// a secret, such as a Discord webhook URL. "" or null removes a secret; a
// mask sent back is refused under its field. A config that isn't an object
// comes back as is, for validation to refuse.
func (s *Service) resolve(typ string, config json.RawMessage, prevType string, prev json.RawMessage) (json.RawMessage, map[string]string, error) {
	if !isObject(config) {
		return config, nil, nil
	}
	if prevType != typ {
		prev = nil
	}
	plain, fields, err := s.secrets(typ).Resolve(config, prev)
	if err != nil || fields == nil {
		return plain, nil, err
	}
	out := make(map[string]string, len(fields))
	for k, msg := range fields {
		out["config."+k] = msg
	}
	return nil, out, nil
}

// prepare resolves the secrets of v's config against prev (see resolve)
// and validates v. It returns v with the plain config, or what is wrong
// per field.
func (s *Service) prepare(v values, prevType string, prev json.RawMessage) (values, map[string]string, error) {
	config, fields, err := s.resolve(v.typ, v.config, prevType, prev)
	if err != nil || fields != nil {
		return v, fields, err
	}
	v.config = config
	return v, s.validate(v), nil
}

// seal encrypts the secrets of a prepared config, for storing.
func (s *Service) seal(typ string, config json.RawMessage) (json.RawMessage, error) {
	sealed, fields, err := s.secrets(typ).Seal(config, nil)
	if err == nil && fields != nil {
		// prepare refused these already.
		err = fmt.Errorf("notification: sealing a prepared config: %v", fields)
	}
	return sealed, err
}

// open decrypts the secrets of a stored config, for a send.
func (s *Service) open(typ string, config json.RawMessage) (json.RawMessage, error) {
	return s.secrets(typ).Open(config)
}

// masked replaces the secrets of a stored config with their masks, for
// the API.
func (s *Service) masked(typ string, config json.RawMessage) json.RawMessage {
	out, err := s.secrets(typ).Mask(config)
	if err != nil {
		// A stored config is a JSON object, so this doesn't happen; if it
		// does, show none of it rather than a secret.
		s.log.Error("masking a channel config failed", "type", typ, "error", err)
		return json.RawMessage("{}")
	}
	return out
}

// errNotFound means the channel in the URL doesn't exist.
var errNotFound = errors.New("notification: channel not found")

// invalidError carries validation problems out of a transaction.
type invalidError struct{ fields map[string]string }

func (e *invalidError) Error() string { return "notification: invalid" }

// inTx runs f in a transaction.
func (s *Service) inTx(ctx context.Context, f func(q *store.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return f(s.q.WithTx(tx)) })
}

// create stores a new channel. A validation problem, or a type that isn't
// available yet, is an *invalidError.
func (s *Service) create(ctx context.Context, v values) (store.NotificationChannel, error) {
	return s.createIn(ctx, s.q, v)
}

// createIn is create through q, such as in a transaction.
func (s *Service) createIn(ctx context.Context, q *store.Queries, v values) (store.NotificationChannel, error) {
	v, fields, err := s.prepare(v, "", nil)
	if err != nil {
		return store.NotificationChannel{}, err
	}
	if fields == nil {
		fields = s.unavailable(v.typ)
	}
	if fields != nil {
		return store.NotificationChannel{}, &invalidError{fields: fields}
	}
	config, err := s.seal(v.typ, v.config)
	if err != nil {
		return store.NotificationChannel{}, err
	}
	return q.CreateNotificationChannel(ctx, store.CreateNotificationChannelParams{
		Name: v.name, Type: v.typ, Config: config, IsDefault: v.isDefault, Enabled: v.enabled, Now: s.now(),
	})
}

// update applies in to a channel. A validation problem is an
// *invalidError. Without a new config, the stored one is decrypted, so it
// is validated and sealed again like a config that was sent; a config sent
// without a secret keeps the stored one.
func (s *Service) update(ctx context.Context, id int64, in input) (store.NotificationChannel, error) {
	var row store.NotificationChannel
	err := s.inTx(ctx, func(q *store.Queries) error {
		var err error
		row, err = s.updateIn(ctx, q, id, in)
		return err
	})
	return row, err
}

// updateIn is update in q's transaction.
func (s *Service) updateIn(ctx context.Context, q *store.Queries, id int64, in input) (store.NotificationChannel, error) {
	var row store.NotificationChannel
	err := func() error {
		old, err := q.GetNotificationChannelForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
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
		v, fields, err := s.prepare(v, old.Type, old.Config)
		if err != nil {
			return err
		}
		if fields == nil && v.typ != old.Type {
			fields = s.unavailable(v.typ)
		}
		if fields != nil {
			return &invalidError{fields: fields}
		}
		config, err := s.seal(v.typ, v.config)
		if err != nil {
			return err
		}
		row, err = q.UpdateNotificationChannel(ctx, store.UpdateNotificationChannelParams{
			ID: id, Name: v.name, Type: v.typ, Config: config, IsDefault: v.isDefault, Enabled: v.enabled, Now: s.now(),
		})
		return err
	}()
	return row, err
}

// remove deletes a channel with its links to monitors and its
// notifications, sent or not.
func (s *Service) remove(ctx context.Context, id int64) error {
	n, err := s.q.DeleteNotificationChannel(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}
