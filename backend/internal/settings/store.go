package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// channel is the Postgres NOTIFY channel a write announces itself on.
const channel = "settings_changed"

// KeyCheckText is what the secret_key_check row decrypts to, under
// KeyCheckContext.
const (
	KeyCheckText    = "statusly"
	KeyCheckContext = "secret_key_check"
)

// SecretContext is the encryption context of an encrypted settings row.
func SecretContext(key string) string { return "settings:" + key }

// IsSecret reports whether key names a secret setting, and whether the
// catalog knows it at all.
func IsSecret(key string) (secret, known bool) {
	e, ok := byName[key]
	if !ok {
		return false, false
	}
	return e.secret(), true
}

// watchRetry is how long Watch waits before it reconnects.
const watchRetry = time.Second

// Store resolves settings and caches the database values. It is safe for
// concurrent use; reads never touch the database.
type Store struct {
	pool   *pgxpool.Pool
	q      *store.Queries
	box    *crypt.Box
	logger *slog.Logger
	env    map[string]any // parsed once: the environment doesn't change

	mu       sync.RWMutex
	db       map[string]any
	onChange []func()

	listening func() // test hook: called each time Watch starts listening
}

// Open checks APP_SECRET_KEY against the database, parses the environment
// and loads the stored settings. It fails when the key is wrong, an
// environment value is invalid or a stored secret won't decrypt, so serve
// never runs with settings it can't read.
func Open(ctx context.Context, pool *pgxpool.Pool, box *crypt.Box, getenv func(string) string, logger *slog.Logger) (*Store, error) {
	s := &Store{
		pool:   pool,
		q:      store.New(pool),
		box:    box,
		logger: logger,
		db:     map[string]any{},
	}
	env, err := EnvValues(getenv)
	if err != nil {
		return nil, err
	}
	s.env = make(map[string]any, len(env))
	for _, v := range env {
		s.env[v.Key] = v.Value
	}
	if err := s.checkKey(ctx); err != nil {
		return nil, err
	}
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// EnvValue is a setting set through its environment variable.
type EnvValue struct {
	// Key is the setting's name, such as "site_name".
	Key string
	// Value is the parsed value: a string, bool or int.
	Value any
	// Secret marks a secret setting, such as smtp_password.
	Secret bool
}

// EnvValues parses every setting set through its environment variable, in
// catalog order. It fails when a value is invalid, naming each variable.
func EnvValues(getenv func(string) string) ([]EnvValue, error) {
	var out []EnvValue
	var errs []error
	for _, e := range catalog {
		raw := getenv(e.envVar())
		if raw == "" {
			continue
		}
		v, err := e.fromEnv(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.envVar(), err))
			continue
		}
		out = append(out, EnvValue{Key: e.name(), Value: v, Secret: e.secret()})
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

// checkKey stores a known text encrypted on first start and decrypts it on
// every start after, so a changed key shows up at once, not on first use.
func (s *Store) checkKey(ctx context.Context) error {
	ct, err := s.box.Encrypt([]byte(KeyCheckText), KeyCheckContext)
	if err != nil {
		return err
	}
	if err := s.q.InsertSecretKeyCheck(ctx, ct); err != nil {
		return fmt.Errorf("store the key check: %w", err)
	}
	stored, err := s.q.GetSecretKeyCheck(ctx)
	if err != nil {
		return fmt.Errorf("read the key check: %w", err)
	}
	if plain, err := s.box.Decrypt(stored, KeyCheckContext); err != nil || string(plain) != KeyCheckText {
		return fmt.Errorf("%w: it is not the key this database was set up with", crypt.ErrDecrypt)
	}
	return nil
}

// Load reads the settings table into the cache. A row that no longer passes
// its setting's check is skipped with a warning, so the default applies; a
// secret that won't decrypt is an error and leaves the cache as it was.
func (s *Store) Load(ctx context.Context) error {
	rows, err := s.q.ListSettings(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	db := make(map[string]any, len(rows))
	for _, row := range rows {
		e, ok := byName[row.Key]
		if !ok {
			continue // from a newer version, or a setting since removed
		}
		raw := row.Value
		if row.Encrypted {
			if raw, err = s.decrypt(row.Key, raw); err != nil {
				return fmt.Errorf("setting %s: %w", row.Key, err)
			}
		}
		v, err := e.fromJSON(raw)
		if err != nil {
			s.logger.Warn("stored setting is invalid; using the default", "key", row.Key, "error", err)
			continue
		}
		db[row.Key] = v
	}
	s.mu.Lock()
	s.db = db
	hooks := s.onChange
	s.mu.Unlock()
	for _, f := range hooks {
		f()
	}
	return nil
}

func (s *Store) decrypt(key string, value []byte) ([]byte, error) {
	var ct string
	if err := json.Unmarshal(value, &ct); err != nil {
		return nil, crypt.ErrDecrypt
	}
	return s.box.Decrypt(ct, SecretContext(key))
}

// OnChange registers f to run after every reload, for code that must push a
// setting somewhere, such as the log level.
func (s *Store) OnChange(f func()) {
	s.mu.Lock()
	s.onChange = append(s.onChange, f)
	s.mu.Unlock()
}

// Get returns a setting's current value.
func Get[T comparable](s *Store, set Setting[T]) T {
	v, _ := s.lookup(set)
	return v.(T)
}

func (s *Store) lookup(e entry) (any, Source) {
	if v, ok := s.env[e.name()]; ok {
		return v, SourceEnv
	}
	s.mu.RLock()
	v, ok := s.db[e.name()]
	s.mu.RUnlock()
	if ok {
		return v, SourceDB
	}
	return e.defaultValue(), SourceDefault
}

// Set stores a setting from its JSON value, as the API receives it. A nil or
// null value resets it to its default. Other backends reload through NOTIFY.
// Errors: ErrUnknown, ErrLocked, ErrMasked and *InvalidError.
func (s *Store) Set(ctx context.Context, key string, value json.RawMessage) error {
	e, ok := byName[key]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, key)
	}
	if _, locked := s.env[key]; locked {
		return fmt.Errorf("%s comes from %s: %w", key, e.envVar(), ErrLocked)
	}
	if len(value) == 0 || string(value) == "null" {
		return s.write(ctx, key, nil, func(q *store.Queries) error { return q.DeleteSetting(ctx, key) })
	}
	if e.secret() {
		var str string
		if json.Unmarshal(value, &str) == nil && crypt.IsMasked(str) {
			return fmt.Errorf("%s: %w", key, ErrMasked)
		}
	}
	v, err := e.fromJSON(value)
	if err != nil {
		return err
	}
	stored, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if e.secret() {
		ct, err := s.box.Encrypt(stored, SecretContext(key))
		if err != nil {
			return err
		}
		if stored, err = json.Marshal(ct); err != nil {
			return err
		}
	}
	return s.write(ctx, key, v, func(q *store.Queries) error {
		return q.UpsertSetting(ctx, store.UpsertSettingParams{Key: key, Value: stored, Encrypted: e.secret()})
	})
}

// write runs change and the NOTIFY in one transaction, then updates this
// backend's cache without waiting for its own notification.
func (s *Store) write(ctx context.Context, key string, v any, change func(*store.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := change(q); err != nil {
			return err
		}
		return q.NotifySettingsChanged(ctx, key)
	})
	if err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	s.mu.Lock()
	if v == nil {
		delete(s.db, key)
	} else {
		s.db[key] = v
	}
	hooks := s.onChange
	s.mu.Unlock()
	for _, f := range hooks {
		f()
	}
	return nil
}

// Watch listens for changes made by any backend and reloads the cache, until
// ctx ends. It holds one pool connection and reconnects when it loses it,
// reloading first so no change made in between is missed.
func (s *Store) Watch(ctx context.Context) {
	for {
		err := s.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		s.logger.Warn("settings watch stopped; retrying", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchRetry):
		}
	}
}

func (s *Store) listen(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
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
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		return err
	}
	if err := s.Load(ctx); err != nil {
		return err
	}
	if s.listening != nil {
		s.listening()
	}
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			return err
		}
		if err := s.Load(ctx); err != nil {
			if ctx.Err() != nil {
				return err
			}
			s.logger.Error("reload settings", "error", err)
		}
	}
}
