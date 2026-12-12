package agents

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// fakeIdentity signs with a fixed key.
type fakeIdentity struct{ key ed25519.PrivateKey }

const fakeInstance = "6f1c1f0e-0000-4000-8000-000000000002"

var testIdentity = fakeIdentity{key: ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))}

func (f fakeIdentity) Identity(context.Context) (agentapi.Identity, error) {
	return agentapi.Identity{InstanceID: fakeInstance, PublicKey: agentapi.EncodePublicKey(f.key.Public().(ed25519.PublicKey))}, nil
}

func (f fakeIdentity) SignMoved(_ context.Context, url string, now time.Time) (agentapi.MovedTo, error) {
	return agentapi.SignMoved(f.key, agentapi.MovedTo{InstanceID: fakeInstance, URL: url, IssuedAt: now}), nil
}

// Agents get the instance identity when they enroll, and agents enrolled
// before it existed can ask for it.
func TestAgentsGetTheIdentity(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("boss@example.com", "admin")
	_, enrollment := admin.create("Office")
	got := e.agent(http.MethodPost, agentapi.EnrollPath, enrollment.Token, "203.0.113.7", report)
	want(t, got, http.StatusOK)
	wantID, _ := testIdentity.Identity(t.Context())
	enrolled := decode[agentapi.Enrolled](t, got.body)
	if enrolled.Identity == nil || *enrolled.Identity != wantID {
		t.Errorf("enrolled identity %+v, want %+v", enrolled.Identity, wantID)
	}

	got = e.agent(http.MethodGet, agentapi.IdentityPath, enrolled.Credential, "203.0.113.7", nil)
	want(t, got, http.StatusOK)
	if id := decode[agentapi.Identity](t, got.body); id != wantID {
		t.Errorf("identity %+v, want %+v", id, wantID)
	}
	want(t, e.agent(http.MethodGet, agentapi.IdentityPath, "", "203.0.113.7", nil), http.StatusUnauthorized)
}

// A master that moved answers agents with the signed new URL, and the
// agents page shows which agents were told.
func TestServeMoved(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("boss@example.com", "admin")
	agent, enrollment := admin.create("Office")
	credential := e.enroll(enrollment.Token)
	admin.create("Spare") // never enrolled

	call := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, agentapi.ConfigPath, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		e.s.ServeMoved(w, r, "https://new.example.com")
		return w
	}
	if w := call("unknown"); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown credential: %d", w.Code)
	}
	if w := call(""); w.Code != http.StatusUnauthorized {
		t.Errorf("no credential: %d", w.Code)
	}

	w := call(credential)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var moved agentapi.Moved
	if err := json.Unmarshal(w.Body.Bytes(), &moved); err != nil {
		t.Fatal(err)
	}
	id, _ := testIdentity.Identity(t.Context())
	if moved.Code != agentapi.MovedCode || moved.MovedTo.URL != "https://new.example.com" {
		t.Errorf("answer %+v", moved)
	}
	if err := agentapi.VerifyMoved(id, moved.MovedTo); err != nil {
		t.Errorf("signature: %v", err)
	}

	first := e.now
	e.now = e.now.Add(time.Minute)
	call(credential) // told again: the first time stays
	got := admin.do(http.MethodGet, "/api/admin/agents", nil)
	want(t, got, http.StatusOK)
	for _, a := range decode[[]Agent](t, got.body["agents"]) {
		switch {
		case a.ID == agent.ID && (a.MovedToldAt == nil || !a.MovedToldAt.Equal(first)):
			t.Errorf("told at %v, want %v", a.MovedToldAt, first)
		case a.ID != agent.ID && a.MovedToldAt != nil:
			t.Errorf("%s told at %v", a.Name, a.MovedToldAt)
		}
	}
}

// After a restore the agents page shows which agents reconnected.
func TestReconnectedAfterRestore(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("boss@example.com", "admin")
	agent, enrollment := admin.create("Office")
	credential := e.enroll(enrollment.Token)

	reconnected := func() *bool {
		got := admin.do(http.MethodGet, "/api/admin/agents", nil)
		want(t, got, http.StatusOK)
		for _, a := range decode[[]Agent](t, got.body["agents"]) {
			if a.ID == agent.ID {
				return a.Reconnected
			}
		}
		t.Fatal("agent not listed")
		return nil
	}
	if r := reconnected(); r != nil {
		t.Errorf("reconnected = %v on a server never restored", *r)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE instance SET restored_at = $1`, e.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if r := reconnected(); r == nil || *r {
		t.Errorf("reconnected = %v before the agent called", r)
	}
	e.now = e.now.Add(2 * time.Minute)
	want(t, e.agent(http.MethodGet, agentapi.MePath, credential, "203.0.113.7", nil), http.StatusOK)
	if r := reconnected(); r == nil || !*r {
		t.Errorf("reconnected = %v after the agent called", r)
	}
	e.now = e.now.Add(reconnectWindow)
	if r := reconnected(); r != nil {
		t.Errorf("reconnected = %v long after the restore", *r)
	}
}
