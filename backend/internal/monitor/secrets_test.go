package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
)

// secretChecker is a monitor type with two secrets, one at the top and one
// nested. It accepts any object and keeps the last config it checked.
type secretChecker struct {
	mu   sync.Mutex
	last json.RawMessage
}

func (*secretChecker) Validate(json.RawMessage) error { return nil }

func (*secretChecker) Secrets() []string { return []string{"token", "auth.password"} }

func (c *secretChecker) Check(_ context.Context, config json.RawMessage) check.Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = config
	return check.Result{Status: check.Up}
}

// checked runs the due checks and returns the config the check got.
func (e *env) checked() map[string]any {
	e.t.Helper()
	e.now = e.now.Add(time.Minute)
	e.drain()
	e.secrets.mu.Lock()
	defer e.secrets.mu.Unlock()
	return decode(e.t, e.secrets.last)
}

func decode(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("config %s: %v", raw, err)
	}
	return m
}

func (e *env) storedConfig(id int64) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT config::text FROM monitors WHERE id = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// Secrets are stored encrypted, shown masked, and checked in plain text. A
// client keeps one by leaving it out, removes it with "" or by dropping the
// object that holds it, and can't send a mask back as one.
func TestConfigSecrets(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	const token, password = "tok_live_0123456789abcd", "correct horse"
	tokenMask := crypt.Mask(token)

	m := e.create(map[string]any{"name": "API", "type": "secret", "config": map[string]any{
		"token": token, "auth": map[string]any{"user": "ada", "password": password}, "port": 8080,
	}})
	steps := []struct {
		name    string
		body    map[string]any // PATCH; nil checks the monitor as created
		fields  []string       // refused with these fields
		shown   map[string]any // the config the API answers
		checked map[string]any // the config the check gets
	}{
		{
			name:    "created",
			shown:   map[string]any{"token": tokenMask, "auth": map[string]any{"user": "ada", "password": "…"}, "port": 8080.0},
			checked: map[string]any{"token": token, "auth": map[string]any{"user": "ada", "password": password}, "port": 8080.0},
		},
		{
			name:    "another field changed",
			body:    map[string]any{"name": "API v2"},
			shown:   map[string]any{"token": tokenMask, "auth": map[string]any{"user": "ada", "password": "…"}, "port": 8080.0},
			checked: map[string]any{"token": token, "auth": map[string]any{"user": "ada", "password": password}, "port": 8080.0},
		},
		{
			name:   "masks sent back",
			body:   map[string]any{"config": map[string]any{"token": tokenMask, "auth": map[string]any{"user": "ada", "password": "…"}}},
			fields: []string{"config.auth.password", "config.token"},
		},
		{
			name:    "secrets left out are kept",
			body:    map[string]any{"config": map[string]any{"auth": map[string]any{"user": "bob"}}},
			shown:   map[string]any{"token": tokenMask, "auth": map[string]any{"user": "bob", "password": "…"}},
			checked: map[string]any{"token": token, "auth": map[string]any{"user": "bob", "password": password}},
		},
		{
			name:    "new secret",
			body:    map[string]any{"config": map[string]any{"token": "tok_test_9876543210wxyz", "auth": map[string]any{"user": "bob"}}},
			shown:   map[string]any{"token": "tok_test_…wxyz", "auth": map[string]any{"user": "bob", "password": "…"}},
			checked: map[string]any{"token": "tok_test_9876543210wxyz", "auth": map[string]any{"user": "bob", "password": password}},
		},
		{
			name:    "removed",
			body:    map[string]any{"config": map[string]any{"token": "", "port": 9090}},
			shown:   map[string]any{"port": 9090.0},
			checked: map[string]any{"port": 9090.0},
		},
	}
	for _, st := range steps {
		if st.body != nil {
			got := e.do(http.MethodPatch, path(m, ""), st.body)
			if st.fields != nil {
				want(t, got, http.StatusUnprocessableEntity)
				fields, _ := got.body["fields"].(map[string]any)
				for _, f := range st.fields {
					if _, ok := fields[f]; !ok || len(fields) != len(st.fields) {
						t.Errorf("%s: fields %v, want %v", st.name, fields, st.fields)
					}
				}
				continue
			}
			want(t, got, http.StatusOK)
			m = monitorOf(t, got)
		}
		if shown := decode(t, m.Config); !reflect.DeepEqual(shown, st.shown) {
			t.Errorf("%s: API shows %v, want %v", st.name, shown, st.shown)
		}
		if stored := e.storedConfig(m.ID); strings.Contains(stored, password) || strings.Contains(stored, "_0123456789") ||
			strings.Contains(stored, "_9876543210") || strings.Contains(stored, "…") {
			t.Errorf("%s: stored config %s holds a secret or a mask", st.name, stored)
		}
		if checked := e.checked(); !reflect.DeepEqual(checked, st.checked) {
			t.Errorf("%s: check got %v, want %v", st.name, checked, st.checked)
		}
	}
}

// A secret that doesn't decrypt, after APP_SECRET_KEY changed, shows as a
// bare mask, and its checks are down with a clear message.
func TestConfigSecretsWrongKey(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	m := e.create(map[string]any{"name": "API", "type": "secret", "config": map[string]any{"token": "tok_live_0123456789abcd"}})

	other, err := crypt.New(bytes.Repeat([]byte{8}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	e.s.box = other

	got := e.do(http.MethodGet, path(m, ""), nil)
	want(t, got, http.StatusOK)
	if shown := decode(t, monitorOf(t, got).Config); shown["token"] != "…" {
		t.Errorf("token shows as %v, want the bare mask", shown["token"])
	}
	e.drain()
	results := e.results(m.ID)
	wantMsg := "the stored secret token: " + crypt.ErrDecrypt.Error()
	if len(results) != 1 || results[0].status != "down" || results[0].message != wantMsg {
		t.Errorf("results %+v, want one down %q", results, wantMsg)
	}
}
