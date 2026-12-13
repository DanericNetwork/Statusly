package agents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/store"
	"github.com/DanericNetwork/statusly/backend/internal/transfer"
)

// withBuiltin turns the built-in agent on, with a fresh shared directory,
// on a server whose setup is finished.
func (e *env) withBuiltin() string {
	dir := e.withBuiltinBeforeSetup()
	e.finishSetup()
	return dir
}

func (e *env) withBuiltinBeforeSetup() string {
	dir := e.t.TempDir()
	e.s.builtin = Builtin{Dir: dir}
	return dir
}

func (e *env) finishSetup() {
	e.t.Helper()
	q := store.New(e.pool)
	if err := q.EnsureSetupState(e.t.Context(), nil); err != nil {
		e.t.Fatal(err)
	}
	if _, err := q.FinishSetup(e.t.Context(), e.now); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) ensureBuiltin() {
	e.t.Helper()
	if err := e.s.ensureBuiltin(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
}

// storeCredential keeps a credential in dir as agent.Enroll would.
func storeCredential(t *testing.T, dir string, id int64, credential string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"master": "http://backend:8080", "agent_id": id, "credential": credential})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credential.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func listBuiltin(t *testing.T, admin *browser) ([]Agent, BuiltinState) {
	t.Helper()
	got := admin.do(http.MethodGet, "/api/admin/agents", nil)
	want(t, got, http.StatusOK)
	return decode[[]Agent](t, got.body["agents"]), decode[BuiltinState](t, got.body["builtin"])
}

// The master makes its built-in agent, leaves it a token, and stops once
// the agent enrolled with it.
func TestBuiltinAgentIsMadeAndEnrolled(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	dir := e.withBuiltin()

	e.ensureBuiltin()
	token := agent.BuiltinToken(dir)
	if token == "" {
		t.Fatal("no token left for the built-in agent")
	}
	agents, state := listBuiltin(t, admin)
	if len(agents) != 1 || !agents[0].Builtin || agents[0].Name != BuiltinName || agents[0].Status != StatusPending {
		t.Fatalf("agents %+v", agents)
	}
	if state != (BuiltinState{Available: true}) {
		t.Errorf("state %+v", state)
	}

	// A token that waits stays.
	e.ensureBuiltin()
	if got := agent.BuiltinToken(dir); got != token {
		t.Errorf("the waiting token was replaced")
	}

	credential := e.enroll(token)
	storeCredential(t, dir, agents[0].ID, credential)
	e.ensureBuiltin()
	if got := agent.BuiltinToken(dir); got != "" {
		t.Errorf("the used token is still there")
	}
	agents, _ = listBuiltin(t, admin)
	if len(agents) != 1 || agents[0].Status != StatusOnline {
		t.Fatalf("agents %+v", agents)
	}

	// A credential that isn't the agent's, as after a restore on another
	// server, gets a new token.
	storeCredential(t, dir, agents[0].ID, "someone-elses")
	e.ensureBuiltin()
	again := agent.BuiltinToken(dir)
	if again == "" || again == token {
		t.Fatalf("token %q after the credential changed", again)
	}
	e.enroll(again)
}

// Before setup the master makes no built-in agent, so a restore in the
// setup wizard still finds the database empty.
func TestBuiltinAgentWaitsForSetup(t *testing.T) {
	e := newEnv(t)
	dir := e.withBuiltinBeforeSetup()
	e.ensureBuiltin()
	if agent.BuiltinToken(dir) != "" {
		t.Error("a token before setup")
	}
	if has, err := transfer.HasData(t.Context(), e.pool); err != nil || has {
		t.Fatalf("has data %v, %v", has, err)
	}
	e.finishSetup()
	e.ensureBuiltin()
	if agent.BuiltinToken(dir) == "" {
		t.Error("no token after setup")
	}
}

// Revoking the built-in agent sticks until an admin adds it back.
func TestBuiltinAgentRevokeSticks(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	dir := e.withBuiltin()
	e.ensureBuiltin()
	agents, _ := listBuiltin(t, admin)

	want(t, admin.do(http.MethodDelete, agentPath(agents[0].ID, ""), nil), http.StatusNoContent)
	if agent.BuiltinToken(dir) != "" {
		t.Error("revoking left the token")
	}
	e.ensureBuiltin()
	agents, state := listBuiltin(t, admin)
	if len(agents) != 0 || state != (BuiltinState{Available: true, Removed: true}) {
		t.Fatalf("after revoking: agents %+v, state %+v", agents, state)
	}

	got := admin.do(http.MethodPost, "/api/admin/agents/builtin", nil)
	want(t, got, http.StatusCreated)
	if a := decode[Agent](t, got.body["agent"]); !a.Builtin || a.Status != StatusPending {
		t.Errorf("added back %+v", a)
	}
	if agent.BuiltinToken(dir) == "" {
		t.Error("no token after adding it back")
	}
	if _, state := listBuiltin(t, admin); state.Removed {
		t.Error("still removed")
	}
}

// Without its directory, a master has no built-in agent.
func TestNoBuiltinAgentWithoutDir(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	if _, state := listBuiltin(t, admin); state.Available {
		t.Errorf("state %+v", state)
	}
	want(t, admin.do(http.MethodPost, "/api/admin/agents/builtin", nil), http.StatusNotFound)
}

// An agent of the same name stays; the built-in one gets a number.
func TestBuiltinAgentNameTaken(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	admin.create(BuiltinName)
	e.withBuiltin()
	e.ensureBuiltin()
	agents, _ := listBuiltin(t, admin)
	names := map[string]bool{}
	for _, a := range agents {
		names[a.Name] = a.Builtin
	}
	if builtin, ok := names[BuiltinName+" 2"]; !ok || !builtin || names[BuiltinName] {
		t.Errorf("agents %+v", agents)
	}
}

// The master hands out the built-in agent's tokens, local alerts are no use
// on it, and it isn't told to follow a move.
func TestBuiltinAgentLimits(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	dir := e.withBuiltin()
	e.ensureBuiltin()
	agents, _ := listBuiltin(t, admin)
	id := agents[0].ID

	got := admin.do(http.MethodPost, agentPath(id, "/enrollment-token"), nil)
	want(t, got, http.StatusConflict)
	if got.body["code"] != "builtin" {
		t.Errorf("answer %s", got.raw)
	}
	got = admin.do(http.MethodPatch, agentPath(id, ""), map[string]any{"allow_local_alerts": true})
	want(t, got, http.StatusUnprocessableEntity)
	want(t, admin.do(http.MethodPatch, agentPath(id, ""), map[string]any{"name": "Box"}), http.StatusOK)

	credential := e.enroll(agent.BuiltinToken(dir))
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, agentapi.ConfigPath, nil)
	r.Header.Set("Authorization", "Bearer "+credential)
	w := httptest.NewRecorder()
	e.s.ServeMoved(w, r, "https://new.example.com")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", w.Code)
	}
	var answer map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer["code"] != "moving" || answer["moved_to"] != nil {
		t.Errorf("answer %s", w.Body)
	}
	agents, _ = listBuiltin(t, admin)
	if agents[0].MovedToldAt != nil {
		t.Errorf("told at %v", agents[0].MovedToldAt)
	}
}
