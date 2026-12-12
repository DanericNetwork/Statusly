package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

const testInstance = "6f1c1f0e-0000-4000-8000-000000000001"

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func identityOf(key ed25519.PrivateKey) agentapi.Identity {
	return agentapi.Identity{InstanceID: testInstance, PublicKey: agentapi.EncodePublicKey(key.Public().(ed25519.PublicKey))}
}

// withIdentity makes m the instance testInstance with key.
func (m *fakeMaster) withIdentity(key ed25519.PrivateKey) *fakeMaster {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instanceID, m.key = testInstance, key
	return m
}

// moveTo puts m in masterMoved, telling agents to go to url, signed with
// key.
func (m *fakeMaster) moveTo(url string, key ed25519.PrivateKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.moved = agentapi.SignMoved(key, agentapi.MovedTo{InstanceID: testInstance, URL: url, IssuedAt: time.Now()})
	m.mode = masterMoved
}

func (m *fakeMaster) writeMoved(w http.ResponseWriter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeMovedLocked(w)
}

func (m *fakeMaster) writeMovedLocked(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(agentapi.Moved{Error: "moved", Code: agentapi.MovedCode, MovedTo: m.moved})
}

func (m *fakeMaster) serveMe(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(agentapi.Me{Agent: agentapi.Agent{ID: 3, Name: "Office"}})
}

func (m *fakeMaster) serveIdentity(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key == nil || r.Header.Get("Authorization") != "Bearer secret" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(identityOf(m.key))
}

func (m *fakeMaster) serveChallenge(w http.ResponseWriter, r *http.Request) {
	var in agentapi.Challenge
	_ = json.NewDecoder(r.Body).Decode(&in)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key == nil || !agentapi.CheckChallenge(in.Challenge) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	_ = json.NewEncoder(w).Encode(agentapi.SignChallenge(m.key, m.instanceID, in.Challenge))
}

// enrolledWithIdentity is enrolledDir with the instance identity of key.
func enrolledWithIdentity(t *testing.T, master string, key ed25519.PrivateKey) string {
	t.Helper()
	dir := t.TempDir()
	id := identityOf(key)
	err := saveCredential(dir, credential{Master: master, AgentID: 3, AgentName: "Office", Credential: "secret",
		InstanceID: id.InstanceID, PublicKey: id.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func readCredential(t *testing.T, dir string) credential {
	t.Helper()
	c, err := loadCredential(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// logs collects what an agent logs.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) has(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.buf.String(), s)
}

func startAgentLogged(t *testing.T, dir string, checks *check.Registry, l *logs, env string) *agentRun {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	r := &agentRun{cancel: cancel, done: make(chan error, 1)}
	logger := slog.New(slog.NewTextHandler(l, nil))
	go func() {
		r.done <- Run(ctx, Options{
			StateDir: dir, Version: "test", Checks: checks, Logger: logger, PollWait: 50 * time.Millisecond, MasterEnv: env,
		})
	}()
	return r
}

func counterChecks() (*counter, *check.Registry) {
	c := &counter{}
	checks := check.NewRegistry()
	checks.Register("counter", c)
	return c, checks
}

// Acceptance: after a move to a new domain the agent follows the master by
// itself, keeps the new URL, and uploads the results it kept during the
// move to the new master, none missing and none twice.
func TestFollowsTheMasterToItsNewAddress(t *testing.T) {
	key := newKey(t)
	old := newFakeMaster(t).withIdentity(key)
	moved := newFakeMaster(t).withIdentity(key)
	c, checks := counterChecks()
	dir := enrolledWithIdentity(t, old.srv.URL, key)
	l := &logs{}
	run := startAgentLogged(t, dir, checks, l, old.srv.URL)
	defer run.stop(t)

	waitFor(t, "the first results", func() bool { return len(old.messages()) >= 1 })
	old.set(masterMoving)
	before := c.n.Load()
	waitFor(t, "checks during the move", func() bool { return c.n.Load() >= before+3 })
	kept := c.n.Load()
	old.moveTo(moved.srv.URL, key)

	waitFor(t, "results on the new master", func() bool { return len(moved.messages()) > 0 })
	cred := readCredential(t, dir)
	if cred.Master != moved.srv.URL || cred.FollowedFrom != old.srv.URL || cred.FollowedAt == nil {
		t.Errorf("credential: master %q, followed from %q at %v", cred.Master, cred.FollowedFrom, cred.FollowedAt)
	}
	if cred.Credential != "secret" || cred.PublicKey != identityOf(key).PublicKey {
		t.Errorf("credential lost its secret or key: %+v", cred)
	}

	total := stopChecks(t, moved, c, "r2")
	wantInOrder(t, append(old.messages(), moved.messages()...), max(kept, total-1))
	if !l.has("followed the master to its new address") {
		t.Error("the follow wasn't logged")
	}
	if !l.has(MasterURLEnv + " is ignored") {
		t.Error("no warning about the stale " + MasterURLEnv)
	}
}

// Acceptance: an agent that was offline during the move follows as soon as
// it reaches the old master, and a restart keeps the new master.
func TestOfflineAgentFollowsWhenItStarts(t *testing.T) {
	key := newKey(t)
	old := newFakeMaster(t).withIdentity(key)
	moved := newFakeMaster(t).withIdentity(key)
	old.moveTo(moved.srv.URL, key)
	c, checks := counterChecks()
	dir := enrolledWithIdentity(t, old.srv.URL, key)

	run := startAgentLogged(t, dir, checks, &logs{}, "")
	waitFor(t, "results on the new master", func() bool { return len(moved.messages()) > 0 })
	run.stop(t)

	moved.setConfig(agentapi.Config{Revision: "r2", Monitors: []agentapi.Monitor{}})
	old.set(masterDown) // the old master is switched off
	run = startAgentLogged(t, dir, checks, &logs{}, "")
	defer run.stop(t)
	total := stopChecks(t, moved, c, "r3")
	if len(old.messages()) != 0 {
		t.Errorf("the old master stored %v", old.messages())
	}
	wantInOrder(t, moved.messages(), total-1)
}

// Acceptance: a moved_to with a bad signature is ignored and logged, and so
// is one that points at a server without the instance key.
func TestIgnoresAMoveItCantTrust(t *testing.T) {
	key := newKey(t)
	for name, tc := range map[string]struct{ signer, target ed25519.PrivateKey }{
		"bad signature": {signer: newKey(t), target: key},
		"impostor":      {signer: key, target: newKey(t)},
	} {
		t.Run(name, func(t *testing.T) {
			old := newFakeMaster(t).withIdentity(key)
			other := newFakeMaster(t).withIdentity(tc.target)
			_, checks := counterChecks()
			dir := enrolledWithIdentity(t, old.srv.URL, key)
			l := &logs{}
			run := startAgentLogged(t, dir, checks, l, "")
			defer run.stop(t)

			waitFor(t, "the first results", func() bool { return len(old.messages()) >= 1 })
			old.moveTo(other.srv.URL, tc.signer)
			want := map[string]string{
				"bad signature": "ignored a moved_to that isn't signed with the instance key",
				"impostor":      "the new one can't be used yet",
			}[name]
			waitFor(t, "the refusal in the log", func() bool { return l.has(want) })
			time.Sleep(200 * time.Millisecond)
			if got := readCredential(t, dir).Master; got != old.srv.URL {
				t.Errorf("the agent followed to %s", got)
			}
			if n := len(other.messages()); n != 0 {
				t.Errorf("the other server got %d results", n)
			}
		})
	}
}

// An agent enrolled before the instance key existed fetches it from its
// master, so it can follow a later move.
func TestFetchesTheInstanceKey(t *testing.T) {
	key := newKey(t)
	m := newFakeMaster(t).withIdentity(key)
	_, checks := counterChecks()
	dir := enrolledDir(t, m.srv.URL)
	run := startAgentLogged(t, dir, checks, &logs{}, "")
	defer run.stop(t)
	waitFor(t, "the instance key", func() bool {
		c, err := loadCredential(dir)
		return err == nil && c.PublicKey != ""
	})
	if c := readCredential(t, dir); c.InstanceID != testInstance || c.PublicKey != identityOf(key).PublicKey {
		t.Errorf("identity %q %q", c.InstanceID, c.PublicKey)
	}
}

// "statusly agent set-master" checks the new master the same way.
func TestSetMaster(t *testing.T) {
	key := newKey(t)
	old := newFakeMaster(t).withIdentity(key)
	ctx := t.Context()

	t.Run("same instance", func(t *testing.T) {
		moved := newFakeMaster(t).withIdentity(key)
		dir := enrolledWithIdentity(t, old.srv.URL, key)
		if err := SetMaster(ctx, SetMasterOptions{StateDir: dir, Master: moved.srv.URL + "/", Logger: discard}); err != nil {
			t.Fatal(err)
		}
		if c := readCredential(t, dir); c.Master != moved.srv.URL || c.FollowedFrom != old.srv.URL {
			t.Errorf("master %q, from %q", c.Master, c.FollowedFrom)
		}
	})
	t.Run("impostor", func(t *testing.T) {
		other := newFakeMaster(t).withIdentity(newKey(t))
		dir := enrolledWithIdentity(t, old.srv.URL, key)
		err := SetMaster(ctx, SetMasterOptions{StateDir: dir, Master: other.srv.URL, Logger: discard})
		if err == nil || !strings.Contains(err.Error(), "not this instance") {
			t.Fatalf("err = %v", err)
		}
		if c := readCredential(t, dir); c.Master != old.srv.URL {
			t.Errorf("master %q", c.Master)
		}
	})
	t.Run("no key yet, old master still there", func(t *testing.T) {
		moved := newFakeMaster(t).withIdentity(key)
		dir := enrolledDir(t, old.srv.URL)
		if err := SetMaster(ctx, SetMasterOptions{StateDir: dir, Master: moved.srv.URL, Logger: discard}); err != nil {
			t.Fatal(err)
		}
		if c := readCredential(t, dir); c.Master != moved.srv.URL || c.PublicKey == "" {
			t.Errorf("credential %+v", c)
		}
	})
	t.Run("no key and no old master", func(t *testing.T) {
		moved := newFakeMaster(t).withIdentity(key)
		dir := enrolledDir(t, "http://127.0.0.1:1")
		if err := SetMaster(ctx, SetMasterOptions{StateDir: dir, Master: moved.srv.URL, Logger: discard}); err == nil {
			t.Fatal("set-master worked without a key to check with")
		}
	})
}
