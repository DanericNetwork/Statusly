// Package identity holds the instance identity: the instance id (the
// instance table) and an Ed25519 key pair (the secret setting
// instance_key). An export carries both, so a master restored on a new
// server is the same instance with the same key.
//
// Agents keep the public key. After a move the old master tells them the
// new URL in a message signed with the key, and the new master proves it
// holds the key by signing a challenge (agentapi.ChallengePath), so an
// agent never follows anyone else.
package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/localdial"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

// checkTimeout bounds the check of another server's identity.
const checkTimeout = 15 * time.Second

// ErrNoKey means the instance has no key yet.
var ErrNoKey = errors.New("this instance has no instance key yet")

// Service reads the identity and signs with its key.
type Service struct {
	pool *pgxpool.Pool
	cfg  *settings.Store
	log  *slog.Logger
	http *http.Client
	// byIP limits challenges per client IP.
	byIP *ratelimit.Limiter
}

// New returns a Service. A nil logger means slog.Default().
func New(pool *pgxpool.Pool, cfg *settings.Store, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool: pool, cfg: cfg, log: logger.With("area", "identity"),
		http: checkClient(""),
		byIP: ratelimit.New(time.Second, 30),
	}
}

// checkClient returns the client that checks other servers. It dials alias
// in place of localhost, unless alias is empty (see localdial).
func checkClient(alias string) *http.Client {
	return &http.Client{
		Timeout:   checkTimeout,
		Transport: localdial.Transport(alias, checkTimeout),
		// The URL an admin entered must answer itself.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// SetHTTPClient replaces the client that checks other servers (tests).
func (s *Service) SetHTTPClient(c *http.Client) { s.http = c }

// SetLocalhostAlias makes the check of another server dial alias in place
// of localhost, as a direct transfer does (localdial.Env). The dev stack
// needs it to tell agents about a second dev stack on the same machine.
func (s *Service) SetLocalhostAlias(alias string) { s.http = checkClient(alias) }

// EnsureKey generates the instance key on first start and stores it as a
// secret setting. A key from INSTANCE_KEY, or one stored before (or
// restored from an export), is kept: agents trust it.
//
// Two backends that start together on an empty database may both generate
// one; the last write wins, and settings.Watch brings both to it within
// moments, before any agent can have enrolled.
func (s *Service) EnsureKey(ctx context.Context) error {
	if settings.Get(s.cfg, settings.InstanceKey) != "" {
		return nil
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return fmt.Errorf("generate the instance key: %w", err)
	}
	value, err := json.Marshal(base64.RawURLEncoding.EncodeToString(seed))
	if err != nil {
		return err
	}
	if err := s.cfg.Set(ctx, settings.InstanceKey.Name(), value); err != nil {
		return fmt.Errorf("store the instance key: %w", err)
	}
	s.log.InfoContext(ctx, "generated the instance key")
	return nil
}

// Key is the instance's private key, as the settings say now.
func (s *Service) Key() (ed25519.PrivateKey, error) {
	raw := settings.Get(s.cfg, settings.InstanceKey)
	if raw == "" {
		return nil, ErrNoKey
	}
	seed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the instance key is not an Ed25519 seed")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// InstanceID is the instance's id.
func (s *Service) InstanceID(ctx context.Context) (string, error) {
	var id string
	if err := s.pool.QueryRow(ctx, `SELECT id::text FROM instance`).Scan(&id); err != nil {
		return "", fmt.Errorf("read the instance id: %w", err)
	}
	return id, nil
}

// Identity is the instance id and public key.
func (s *Service) Identity(ctx context.Context) (agentapi.Identity, error) {
	key, err := s.Key()
	if err != nil {
		return agentapi.Identity{}, err
	}
	id, err := s.InstanceID(ctx)
	if err != nil {
		return agentapi.Identity{}, err
	}
	return agentapi.Identity{InstanceID: id, PublicKey: agentapi.EncodePublicKey(key.Public().(ed25519.PublicKey))}, nil
}

// SignMoved signs the message that tells agents the instance moved to url.
func (s *Service) SignMoved(ctx context.Context, url string, now time.Time) (agentapi.MovedTo, error) {
	key, err := s.Key()
	if err != nil {
		return agentapi.MovedTo{}, err
	}
	id, err := s.InstanceID(ctx)
	if err != nil {
		return agentapi.MovedTo{}, err
	}
	return agentapi.SignMoved(key, agentapi.MovedTo{InstanceID: id, URL: url, IssuedAt: now}), nil
}

// ErrOtherInstance means the server checked is not this instance, or
// can't prove it holds this instance's key.
var ErrOtherInstance = agentapi.ErrOtherInstance

// Check asks the server at url to sign a challenge, and checks that it is
// this instance with this key. An unreachable server or an unexpected
// answer is an error; another instance is ErrOtherInstance.
func (s *Service) Check(ctx context.Context, url string) error {
	me, err := s.Identity(ctx)
	if err != nil {
		return err
	}
	return agentapi.CheckIdentity(ctx, s.http, url, me)
}

// Routes returns POST /api/instance/challenge, which takes no session or
// credential.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"POST " + agentapi.ChallengePath: http.HandlerFunc(s.serveChallenge),
	}
}

func (s *Service) serveChallenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if ip, ok := clientip.From(r); ok {
		if allowed, wait := s.byIP.Allow(ip.String()); !allowed {
			secs := int64((wait + time.Second - 1) / time.Second)
			w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
			writeJSON(w, http.StatusTooManyRequests, apiError{Error: "Too many tries. Wait and try again.", Code: "too_many_requests"})
			return
		}
	}
	var in agentapi.Challenge
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || !agentapi.CheckChallenge(in.Challenge) {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "Send a challenge of 32 random bytes, base64url without padding.", Code: "invalid"})
		return
	}
	key, err := s.Key()
	if err == nil {
		var id string
		if id, err = s.InstanceID(r.Context()); err == nil {
			writeJSON(w, http.StatusOK, agentapi.SignChallenge(key, id, in.Challenge))
			return
		}
	}
	s.log.ErrorContext(r.Context(), "answering a challenge failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}

// apiError is the API's error format (see internal/server).
type apiError struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
