package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// counter is a monitor type whose checks are numbered from 1 up in their
// messages, so the master can tell whether one is missing or came twice.
type counter struct{ n atomic.Int64 }

func (c *counter) Validate(json.RawMessage) error { return nil }

func (c *counter) Check(context.Context, json.RawMessage) check.Result {
	return check.Result{Status: check.Up, Message: strconv.FormatInt(c.n.Add(1), 10)}
}

// The ways the fake master can be.
const (
	masterUp   = iota
	masterDown // every call fails with 503, as behind a proxy while it restarts
	masterLoss // results are stored, but the answer never reaches the agent
	// masterMoving is move mode: every agent call answers 503 with code
	// "moving" until the move is cancelled or the new master is up.
	masterMoving
	// masterMoved is a master that moved: every agent call answers 503
	// with code "moved" and the signed new URL (see fakeMaster.moved).
	masterMoved
)

// fakeMaster serves the agent API from memory, with the master's rules for
// batch numbers: a batch is stored once, and the answer is the highest
// number stored.
type fakeMaster struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	mode     int
	config   agentapi.Config
	ackedSeq int64
	stored   []string // the messages of the results stored, in order
	results  []agentapi.Result
	// The instance identity (see follow_test.go): the key the master
	// signs with, and what it answers in masterMoved.
	instanceID string
	key        ed25519.PrivateKey
	moved      agentapi.MovedTo
}

func newFakeMaster(t *testing.T) *fakeMaster {
	m := &fakeMaster{t: t, config: agentapi.Config{Revision: "r1", Monitors: []agentapi.Monitor{{
		ID: 7, Name: "Counter", Type: "counter", Config: json.RawMessage(`{}`), IntervalSeconds: 1, TimeoutSeconds: 1,
	}}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agentapi.ConfigPath, m.serveConfig)
	mux.HandleFunc("POST "+agentapi.ResultsPath, m.serveResults)
	mux.HandleFunc("GET "+agentapi.MePath, m.serveMe)
	mux.HandleFunc("GET "+agentapi.IdentityPath, m.serveIdentity)
	mux.HandleFunc("POST "+agentapi.ChallengePath, m.serveChallenge)
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *fakeMaster) set(mode int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
}

func (m *fakeMaster) setConfig(cfg agentapi.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = cfg
}

func (m *fakeMaster) messages() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.stored)
}

func (m *fakeMaster) serveConfig(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	mode, cfg := m.mode, m.config
	m.mu.Unlock()
	if mode == masterDown {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if mode == masterMoving {
		writeMoving(w)
		return
	}
	if mode == masterMoved {
		m.writeMoved(w)
		return
	}
	if r.Header.Get("If-None-Match") == `"`+cfg.Revision+`"` {
		// The real master waits; a short wait keeps the poll loop calm.
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_ = json.NewEncoder(w).Encode(cfg)
}

func (m *fakeMaster) serveResults(w http.ResponseWriter, r *http.Request) {
	var b agentapi.Batch
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		m.t.Errorf("batch: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mode == masterDown {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if m.mode == masterMoving {
		writeMoving(w)
		return
	}
	if m.mode == masterMoved {
		m.writeMovedLocked(w)
		return
	}
	if r.UserAgent() != agentapi.UserAgent("test") {
		m.t.Errorf("User-Agent %q", r.UserAgent())
	}
	if b.Seq > m.ackedSeq {
		for _, res := range b.Results {
			m.stored = append(m.stored, res.Message)
			m.results = append(m.results, res)
		}
		m.ackedSeq = b.Seq
	}
	if m.mode == masterLoss {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	_ = json.NewEncoder(w).Encode(agentapi.Ack{AckedSeq: m.ackedSeq})
}

// agentRun is one run of the agent in the background.
type agentRun struct {
	cancel context.CancelFunc
	done   chan error
}

func startAgent(t *testing.T, dir string, checks *check.Registry) *agentRun {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	r := &agentRun{cancel: cancel, done: make(chan error, 1)}
	go func() {
		r.done <- Run(ctx, Options{
			StateDir: dir, Version: "test", Checks: checks, Logger: discard, PollWait: 50 * time.Millisecond,
		})
	}()
	return r
}

func (r *agentRun) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the agent didn't stop")
	}
}

func enrolledDir(t *testing.T, master string) string {
	t.Helper()
	dir := t.TempDir()
	if err := saveCredential(dir, credential{Master: master, AgentID: 3, AgentName: "Office", Credential: "secret"}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// waitFor polls cond until it holds, or fails after a while.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// wantInOrder checks that the master stored the checks 1 to n, each once,
// in order, with n at least atLeast.
func wantInOrder(t *testing.T, got []string, atLeast int64) {
	t.Helper()
	for i, msg := range got {
		if msg != strconv.Itoa(i+1) {
			t.Fatalf("stored %v: a gap or a repeat at %d", got, i)
		}
	}
	if int64(len(got)) < atLeast {
		t.Fatalf("stored %d results, want at least %d", len(got), atLeast)
	}
}

// stopChecks gives the agent a config without monitors and waits until
// every check it made has reached the master, then returns how many.
func stopChecks(t *testing.T, m *fakeMaster, c *counter, revision string) int64 {
	t.Helper()
	m.setConfig(agentapi.Config{Revision: revision, Monitors: []agentapi.Monitor{}})
	var last int64 = -1
	waitFor(t, "every check to reach the master", func() bool {
		n := c.n.Load()
		settled := n == last && int64(len(m.messages())) >= n-1
		last = n
		time.Sleep(200 * time.Millisecond)
		return settled
	})
	return c.n.Load()
}

// Acceptance: while the master is unreachable the agent goes on checking,
// and once it is back every result arrives, none missing and none twice,
// also when the master stored a batch but its answer got lost.
func TestOutageIsBackfilledWithoutGapsOrRepeats(t *testing.T) {
	m := newFakeMaster(t)
	c := &counter{}
	checks := check.NewRegistry()
	checks.Register("counter", c)
	run := startAgent(t, enrolledDir(t, m.srv.URL), checks)
	defer run.stop(t)

	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })
	m.set(masterDown)
	before := c.n.Load()
	waitFor(t, "checks while the master is down", func() bool { return c.n.Load() >= before+3 })
	m.set(masterLoss)
	stored := len(m.messages())
	waitFor(t, "a batch stored with its answer lost", func() bool { return len(m.messages()) > stored })
	m.set(masterUp)
	checked := c.n.Load()

	total := stopChecks(t, m, c, "r2")
	// A check stopped halfway by the config change is dropped, so the
	// last number may never arrive.
	wantInOrder(t, m.messages(), max(checked, total-1))
}

// writeMoving answers the way a master in move mode does.
func writeMoving(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"error":"This server is moving to a new one.","code":"moving"}`))
}

// Acceptance: while the master is in move mode the agent goes on checking
// and keeps its results, and once the move is cancelled it sends every one
// of them to the old master, none missing and none twice.
func TestMoveModeKeepsResultsUntilCancelled(t *testing.T) {
	m := newFakeMaster(t)
	c := &counter{}
	checks := check.NewRegistry()
	checks.Register("counter", c)
	run := startAgent(t, enrolledDir(t, m.srv.URL), checks)
	defer run.stop(t)

	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })
	m.set(masterMoving)
	stored := len(m.messages())
	before := c.n.Load()
	waitFor(t, "checks during the move", func() bool { return c.n.Load() >= before+3 })
	// A batch already in flight when the move started may still land.
	if got := len(m.messages()); got > stored+1 {
		t.Errorf("the master stored %d results during the move", got-stored)
	}
	m.set(masterUp) // the move is cancelled
	checked := c.n.Load()

	total := stopChecks(t, m, c, "r2")
	wantInOrder(t, m.messages(), max(checked, total-1))
}

// Acceptance: an agent restarted while the master is down checks from the
// config it kept, and sends those results once the master is back.
func TestRestartWithoutMasterChecksFromKeptConfig(t *testing.T) {
	m := newFakeMaster(t)
	c := &counter{}
	checks := check.NewRegistry()
	checks.Register("counter", c)
	dir := enrolledDir(t, m.srv.URL)

	first := startAgent(t, dir, checks)
	waitFor(t, "the first results", func() bool { return len(m.messages()) >= 1 })
	m.set(masterDown)
	first.stop(t)

	before := c.n.Load()
	second := startAgent(t, dir, checks)
	waitFor(t, "checks from the kept config", func() bool { return c.n.Load() >= before+2 })
	if err := Healthcheck(dir, time.Now()); err != nil {
		t.Errorf("healthcheck while the master is down: %v", err)
	}
	m.set(masterUp)
	checked := c.n.Load()

	total := stopChecks(t, m, c, "r2")
	second.stop(t)
	wantInOrder(t, m.messages(), max(checked, total-1))
}

// A revoked agent's calls get 401: Run ends with the reason, so a restart
// picks up a credential enrolled meanwhile.
func TestRunEndsWhenTheCredentialIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	err := Run(t.Context(), Options{
		StateDir: enrolledDir(t, srv.URL), Version: "test", Checks: check.NewRegistry(), Logger: discard,
	})
	if !errors.Is(err, errUnauthorized) {
		t.Errorf("run: %v, want errUnauthorized", err)
	}
}

// The agent reports its containers when the list changes, and again after
// a report the master didn't take; an unchanged list isn't sent again.
func TestReportContainers(t *testing.T) {
	var mu sync.Mutex
	var got []agentapi.Containers
	refuse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != agentapi.ContainersPath {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		var in agentapi.Containers
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if refuse {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		got = append(got, in)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var names []string
	var listErr error
	r := &runner{
		log:        discard,
		client:     &client{http: srv.Client(), master: srv.URL, bearer: "credential", userAgent: agentapi.UserAgent("test")},
		containers: func(context.Context) ([]string, error) { return names, listErr },
	}
	var last *agentapi.Containers
	step := func(n []string, err error, masterRefuses bool) {
		names, listErr = n, err
		mu.Lock()
		refuse = masterRefuses
		mu.Unlock()
		last = r.reportContainers(t.Context(), last)
	}
	step([]string{"db", "web"}, nil, false)
	step([]string{"db", "web"}, nil, false)                                    // unchanged: not sent
	step(nil, errors.New("can't reach Docker at /var/run/docker.sock"), false) // the error is news
	step([]string{"web"}, nil, true)                                           // refused: tried again next time
	step([]string{"web"}, nil, false)
	step([]string{"web"}, nil, false)

	want := []agentapi.Containers{
		{Names: []string{"db", "web"}},
		{Names: []string{}, Error: "can't reach Docker at /var/run/docker.sock"},
		{Names: []string{"web"}},
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(want) {
		t.Fatalf("reports %+v, want %+v", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i].Names, want[i].Names) || got[i].Error != want[i].Error {
			t.Errorf("report %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHealthcheck(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	if err := Healthcheck(dir, now); err == nil {
		t.Error("healthy without a heartbeat")
	}
	if err := writeHeartbeat(dir, now); err != nil {
		t.Fatal(err)
	}
	if err := Healthcheck(dir, now.Add(heartbeatMaxAge)); err != nil {
		t.Errorf("a heartbeat at the limit: %v", err)
	}
	if err := Healthcheck(dir, now.Add(heartbeatMaxAge+time.Second)); err == nil {
		t.Error("healthy with a stale heartbeat")
	}
}
