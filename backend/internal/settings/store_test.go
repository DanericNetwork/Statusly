package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func testBox(t *testing.T, fill byte) *crypt.Box {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{fill}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func open(t *testing.T, pool *pgxpool.Pool, vars map[string]string) *Store {
	t.Helper()
	s, err := Open(t.Context(), pool, testBox(t, 1), env(vars), discard)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestPrecedence(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	s := open(t, pool, nil)

	if got := Get(s, SiteName); got != "Statusly" {
		t.Errorf("default site_name = %q", got)
	}
	if info, _ := s.Describe("site_name"); info.Source != SourceDefault || info.Locked {
		t.Errorf("default info = %+v", info)
	}

	if err := s.Set(t.Context(), "site_name", json.RawMessage(`"Ops"`)); err != nil {
		t.Fatal(err)
	}
	if got := Get(s, SiteName); got != "Ops" {
		t.Errorf("db site_name = %q", got)
	}
	if info, _ := s.Describe("site_name"); info.Source != SourceDB || info.Locked {
		t.Errorf("db info = %+v", info)
	}

	// The env var wins over the row, and an empty one counts as unset.
	locked := open(t, pool, map[string]string{"SITE_NAME": "From env", "SIGNUP_OPEN": ""})
	if got := Get(locked, SiteName); got != "From env" {
		t.Errorf("env site_name = %q", got)
	}
	if info, _ := locked.Describe("signup_open"); info.Source != SourceDefault {
		t.Errorf("empty SIGNUP_OPEN gave source %s", info.Source)
	}

	if err := s.Set(t.Context(), "site_name", nil); err != nil {
		t.Fatal(err)
	}
	if got := Get(s, SiteName); got != "Statusly" {
		t.Errorf("reset site_name = %q", got)
	}
}

// Acceptance: a value set through the env var shows as locked, and Set
// returns ErrLocked.
func TestEnvLocks(t *testing.T) {
	s := open(t, dbtest.EmptyDB(t), map[string]string{"SIGNUP_OPEN": "true"})

	info, err := s.Describe("signup_open")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Locked || info.Source != SourceEnv || info.Value != true {
		t.Errorf("info = %+v, want locked env true", info)
	}
	for _, v := range []json.RawMessage{json.RawMessage(`false`), nil} {
		if err := s.Set(t.Context(), "signup_open", v); !errors.Is(err, ErrLocked) {
			t.Errorf("Set(%s) error = %v, want ErrLocked", v, err)
		}
	}
}

func TestSetRefuses(t *testing.T) {
	s := open(t, dbtest.EmptyDB(t), nil)
	tests := []struct {
		key   string
		value string
		want  error
	}{
		{"nope", `1`, ErrUnknown},
		{"default_language", `"fr"`, ErrInvalid},
		{"signup_open", `"yes"`, ErrInvalid},
		{"public_url", `"ftp://x"`, ErrInvalid},
		{"test_api_key", `"sk_live_…a1b2"`, ErrMasked},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if err := s.Set(t.Context(), tt.key, json.RawMessage(tt.value)); !errors.Is(err, tt.want) {
				t.Errorf("Set error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOpenRefusesBadEnv(t *testing.T) {
	_, err := Open(t.Context(), dbtest.EmptyDB(t), testBox(t, 1),
		env(map[string]string{"SIGNUP_OPEN": "maybe", "DEFAULT_LANGUAGE": "fr"}), discard)
	if err == nil || !strings.Contains(err.Error(), "SIGNUP_OPEN") || !strings.Contains(err.Error(), "DEFAULT_LANGUAGE") {
		t.Fatalf("Open error = %v, want both bad variables named", err)
	}
}

// Acceptance: a secret is stored encrypted, comes back masked, and sending
// the mask back is rejected.
func TestSecret(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	s := open(t, pool, nil)
	const secret = "sk_live_51HxYzAbCdEfa1b2"

	if err := s.Set(t.Context(), "test_api_key", json.RawMessage(`"`+secret+`"`)); err != nil {
		t.Fatal(err)
	}

	var stored string
	var encrypted bool
	if err := pool.QueryRow(t.Context(),
		"SELECT value::text, encrypted FROM settings WHERE key = 'test_api_key'").Scan(&stored, &encrypted); err != nil {
		t.Fatal(err)
	}
	if !encrypted || strings.Contains(stored, "sk_live") {
		t.Errorf("stored %s (encrypted=%v), want ciphertext", stored, encrypted)
	}

	if got := Get(s, testSecret); got != secret {
		t.Errorf("Get = %q, want the plain secret", got)
	}
	info, _ := s.Describe("test_api_key")
	if info.Value != "sk_live_…a1b2" || !info.Secret {
		t.Errorf("Describe value = %v, want the mask", info.Value)
	}
	for _, i := range s.List() {
		if i.Key == "test_api_key" && i.Value != "sk_live_…a1b2" {
			t.Errorf("List value = %v, want the mask", i.Value)
		}
	}
	mask, _ := json.Marshal(info.Value)
	if err := s.Set(t.Context(), "test_api_key", mask); !errors.Is(err, ErrMasked) {
		t.Errorf("Set(mask) error = %v, want ErrMasked", err)
	}

	// A second backend with the same key reads it back.
	if got := Get(open(t, pool, nil), testSecret); got != secret {
		t.Errorf("reopened Get = %q", got)
	}
}

// Acceptance (with cmd/statusly): Open fails when APP_SECRET_KEY is wrong.
func TestOpenRefusesWrongKey(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	open(t, pool, nil) // stores the key check under key 1

	_, err := Open(t.Context(), pool, testBox(t, 2), env(nil), discard)
	if !errors.Is(err, crypt.ErrDecrypt) || !strings.Contains(err.Error(), "APP_SECRET_KEY") {
		t.Fatalf("Open with another key: error = %v, want ErrDecrypt naming APP_SECRET_KEY", err)
	}
}

func TestOpenRefusesUndecryptableSecret(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	open(t, pool, nil)
	if _, err := pool.Exec(t.Context(),
		`INSERT INTO settings (key, value, encrypted) VALUES ('test_api_key', '"bm90IGEgY2lwaGVydGV4dA=="', true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), pool, testBox(t, 1), env(nil), discard); !errors.Is(err, crypt.ErrDecrypt) {
		t.Fatalf("Open error = %v, want ErrDecrypt", err)
	}
}

func TestLoadSkipsInvalidRows(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value) VALUES
		('default_language', '"fr"'), ('gone_setting', '1')`); err != nil {
		t.Fatal(err)
	}
	if got := Get(open(t, pool, nil), DefaultLanguage); got != "nl" {
		t.Errorf("default_language = %q, want the default", got)
	}
}

// Acceptance: a change made through one backend reaches another running
// backend's cache within a second, through NOTIFY.
func TestWatch(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	a, b := open(t, pool, nil), open(t, pool, nil)

	listening := make(chan struct{}, 1)
	b.listening = func() { listening <- struct{}{} }
	changed := make(chan struct{}, 10)
	b.OnChange(func() { changed <- struct{}{} })
	go b.Watch(t.Context())
	<-listening
	drain(changed)

	if err := a.Set(t.Context(), "site_name", json.RawMessage(`"Changed"`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(time.Second)
	for Get(b, SiteName) != "Changed" {
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("site_name on b = %q after 1s, want Changed", Get(b, SiteName))
		}
	}
}

// TestWatchReconnects kills Watch's connection and checks that a change made
// while it was gone still arrives.
func TestWatchReconnects(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	a, b := open(t, pool, nil), open(t, pool, nil)
	listening := make(chan struct{}, 2)
	b.listening = func() { listening <- struct{}{} }
	go b.Watch(t.Context())
	<-listening

	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = current_database() AND query LIKE 'LISTEN%' AND pid <> pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	if err := a.Set(t.Context(), "noindex", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-listening:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not reconnect")
	}
	// Watch may have reconnected before the Set and heard it as a notification.
	for deadline := time.Now().Add(time.Second); !Get(b, NoIndex); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("noindex on b is false after the reconnect, want true")
		}
	}
}

func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
