package identity

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// newService is a Service on a fresh database, with its key, serving its
// routes.
func newService(t *testing.T, env map[string]string) (*Service, *httptest.Server) {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.Open(t.Context(), pool, box, func(k string) string { return env[k] }, discard)
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, cfg, discard)
	if err := s.EnsureKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for pattern, h := range s.Routes() {
		mux.Handle(pattern, h)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, srv
}

func TestEnsureKeyKeepsTheKey(t *testing.T) {
	s, _ := newService(t, nil)
	first, err := s.Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, err := s.Identity(t.Context())
	if err != nil || again != first {
		t.Errorf("identity changed: %+v, then %+v (%v)", first, again, err)
	}
	if _, err := agentapi.DecodePublicKey(first.PublicKey); err != nil || first.InstanceID == "" {
		t.Errorf("identity %+v: %v", first, err)
	}
}

func TestKeyFromEnvironment(t *testing.T) {
	seed := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	s, _ := newService(t, map[string]string{"INSTANCE_KEY": seed})
	key, err := s.Key()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(key.Seed(), bytes.Repeat([]byte{1}, 32)) {
		t.Error("the key from INSTANCE_KEY was not used")
	}
}

func TestCheck(t *testing.T) {
	s, srv := newService(t, nil)
	if err := s.Check(t.Context(), srv.URL); err != nil {
		t.Errorf("check of itself: %v", err)
	}
	_, other := newService(t, nil)
	if err := s.Check(t.Context(), other.URL); !errors.Is(err, ErrOtherInstance) {
		t.Errorf("check of another instance = %v, want ErrOtherInstance", err)
	}
	if err := s.Check(t.Context(), "http://127.0.0.1:1"); err == nil || errors.Is(err, ErrOtherInstance) {
		t.Errorf("check of nothing = %v", err)
	}
}

// With a localhost alias, as in the dev stack, the check of a localhost URL
// dials the alias, as a direct transfer's pull does.
func TestCheckDialsTheLocalhostAlias(t *testing.T) {
	s, srv := newService(t, nil)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	local := "http://localhost:" + u.Port()

	s.SetLocalhostAlias(u.Hostname())
	if err := s.Check(t.Context(), local); err != nil {
		t.Errorf("check of %s via %s: %v", local, u.Hostname(), err)
	}
	s.SetLocalhostAlias("statusly-alias.invalid")
	if err := s.Check(t.Context(), local); err == nil || !strings.Contains(err.Error(), "statusly-alias.invalid") {
		t.Errorf("check of %s with an unreachable alias = %v, want a dial of the alias", local, err)
	}
	if err := s.Check(t.Context(), srv.URL); err == nil {
		t.Errorf("check of %s with an unreachable alias passed: loopback IPs dial the alias too", srv.URL)
	}
}

func TestChallengeRoute(t *testing.T) {
	_, srv := newService(t, nil)
	for _, body := range []string{`{}`, `{"challenge":"short"}`, `not json`} {
		res, err := http.Post(srv.URL+agentapi.ChallengePath, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("challenge %s: status %d, want 422", body, res.StatusCode)
		}
	}
}
