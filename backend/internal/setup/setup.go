// Package setup owns the first-run setup: the setup token, the gate that
// keeps the API closed until setup is finished, and the wizard's API.
//
// Until setup is finished, Gate answers every route outside a short
// allow-list with 503 and sends browsers to /setup. The wizard's routes need
// the setup token in X-Setup-Token. Each step saves as it goes, so a reload
// resumes where the admin left off. Finishing deletes the token; the wizard's
// routes then answer 404 and the gate lets everything through.
package setup

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// TokenEnv overrides the generated setup token. It is never logged.
	TokenEnv = "SETUP_TOKEN"
	// TokenHeader carries the setup token on every wizard call.
	TokenHeader = "X-Setup-Token" //nolint:gosec // a header name, not a credential
	// minEnvToken is the shortest SETUP_TOKEN serve accepts.
	minEnvToken = 16

	// tokenLimit is how many wrong tokens the wizard takes in tokenWindow.
	// The next try, with any token, gets 429 until tokenLockout has passed.
	tokenLimit   = 10
	tokenWindow  = 15 * time.Minute
	tokenLockout = 15 * time.Minute
)

// TokenContext binds the stored token's ciphertext to its use. It must not
// change, or a stored token won't open.
const TokenContext = "setup_token"

// Test runs one of the wizard's test buttons, such as sending a test email.
// admin is who pressed it: the signed-in admin, or in the wizard the first
// admin when this browser isn't signed in. It returns nil when the test
// passes, an error to show the admin when it fails, and an error wrapping
// ErrCannotTest when it can't run yet.
type Test func(ctx context.Context, admin auth.User) error

// ErrCannotTest means a test can't run yet, for example because the
// settings it needs are not filled in. The API answers 409.
var ErrCannotTest = errors.New("this test can't run yet")

// Config holds what the wizard needs.
type Config struct {
	// Version is shown in the token step.
	Version string
	// Settings is where the steps read and write their settings.
	Settings *settings.Store
	// Auth makes the first admin account.
	Auth *auth.Auth
	// Ready reports whether the database can be reached.
	Ready func(ctx context.Context) error
	// UpToDate reports whether every migration has run.
	UpToDate func(ctx context.Context) (bool, error)
	// Integrations are the optional steps between site basics and review,
	// such as email. Each can be skipped.
	Integrations []Step
	// Tests are the test buttons, by name: POST /api/setup/test/{name}.
	Tests map[string]Test
	// Logger receives the setup token and unexpected errors. Nil means
	// slog.Default().
	Logger *slog.Logger
}

// Setup serves the wizard and the gate.
type Setup struct {
	q     *store.Queries
	pool  *pgxpool.Pool
	box   *crypt.Box
	cfg   Config
	log   *slog.Logger
	now   func() time.Time
	steps []Step

	// envToken is SETUP_TOKEN, or empty when the stored token applies.
	envToken string
	// done is set once setup is seen finished. It never goes back, so the
	// gate stops reading the database from then on.
	done atomic.Bool
}

// Open makes the setup row on first start, with a new token, and logs the
// token on every start until setup is finished, unless SETUP_TOKEN overrides
// it. It fails when SETUP_TOKEN is too short or the stored token won't
// decrypt.
func Open(ctx context.Context, pool *pgxpool.Pool, box *crypt.Box, getenv func(string) string, cfg Config) (*Setup, error) {
	s := &Setup{
		q:        store.New(pool),
		pool:     pool,
		box:      box,
		cfg:      cfg,
		log:      cfg.Logger,
		now:      time.Now,
		envToken: getenv(TokenEnv),
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.cfg.Tests == nil {
		s.cfg.Tests = map[string]Test{}
	}
	if s.envToken != "" && utf8.RuneCountInString(s.envToken) < minEnvToken {
		return nil, fmt.Errorf("%s must be at least %d characters", TokenEnv, minEnvToken)
	}
	steps, err := buildSteps(cfg.Integrations)
	if err != nil {
		return nil, err
	}
	s.steps = steps

	ct, err := box.Encrypt([]byte(newToken()), TokenContext)
	if err != nil {
		return nil, err
	}
	if err := s.q.EnsureSetupState(ctx, &ct); err != nil {
		return nil, fmt.Errorf("store the setup token: %w", err)
	}
	st, err := s.q.GetSetupState(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the setup state: %w", err)
	}
	if st.SetupCompletedAt != nil {
		s.done.Store(true)
		return s, nil
	}
	token, err := s.storedToken(st)
	if err != nil {
		return nil, err
	}
	if s.envToken != "" {
		s.log.InfoContext(ctx, "setup is not finished: open /setup with the token from "+TokenEnv)
	} else {
		s.log.InfoContext(ctx, "setup is not finished: open /setup with this token", "setup_token", token)
	}
	return s, nil
}

// storedToken decrypts the token in st.
func (s *Setup) storedToken(st store.SetupState) (string, error) {
	if st.TokenCiphertext == nil {
		return "", errors.New("setup: no setup token is stored")
	}
	plain, err := s.box.Decrypt(*st.TokenCiphertext, TokenContext)
	if err != nil {
		return "", fmt.Errorf("setup token: %w", err)
	}
	return string(plain), nil
}

// Completed reports whether setup is finished. Until it is, every call reads
// the database, so a finish on another backend applies here at once.
func (s *Setup) Completed(ctx context.Context) (bool, error) {
	if s.done.Load() {
		return true, nil
	}
	st, err := s.q.GetSetupState(ctx)
	if err != nil {
		return false, fmt.Errorf("read the setup state: %w", err)
	}
	if st.SetupCompletedAt != nil {
		s.done.Store(true)
		return true, nil
	}
	return false, nil
}

// newToken returns 24 random bytes, base64url: 32 characters that survive
// being copied out of a log line.
func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b) // never fails; see crypto/rand.Read
	return base64.RawURLEncoding.EncodeToString(b)
}
