package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// The agent runs each test the master hands it once, apart from its
// monitors, and sends what it found back under the test's id; a type it
// doesn't know is down with the reason.
func TestAgentRunsTests(t *testing.T) {
	m := newFakeMaster(t)
	m.setConfig(agentapi.Config{Revision: "r1", Monitors: []agentapi.Monitor{}})
	var (
		mu      sync.Mutex
		handed  bool
		results = map[string]agentapi.TestResult{}
	)
	mux := http.NewServeMux()
	mux.Handle("/", m.srv.Config.Handler)
	mux.HandleFunc("GET "+agentapi.TestsPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("authorization %q", r.Header.Get("Authorization"))
		}
		mu.Lock()
		first := !handed
		handed = true
		mu.Unlock()
		out := agentapi.Tests{Tests: []agentapi.Test{}}
		if first {
			out.Tests = []agentapi.Test{
				{ID: 5, Type: "counter", Config: json.RawMessage(`{}`), TimeoutSeconds: 1},
				{ID: 6, Type: "newer", Config: json.RawMessage(`{}`), TimeoutSeconds: 1},
			}
		} else {
			time.Sleep(20 * time.Millisecond) // the real master waits
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("POST "+agentapi.TestsPath+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var res agentapi.TestResult
		if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
			t.Errorf("test result: %v", err)
		}
		mu.Lock()
		results[r.PathValue("id")] = res
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := &counter{}
	checks := check.NewRegistry()
	checks.Register("counter", c)
	run := startAgent(t, enrolledDir(t, srv.URL), checks)
	defer run.stop(t)

	waitFor(t, "both test results", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(results) == 2
	})
	mu.Lock()
	defer mu.Unlock()
	if got := results["5"]; got.Status != "up" || got.Message != "1" {
		t.Errorf("counter test %+v, want up with the first check", got)
	}
	if got := results["6"]; got.Status != "down" || !strings.Contains(got.Message, `can't check "newer"`) {
		t.Errorf("unknown type test %+v, want down saying the agent can't check it", got)
	}
	if n := c.n.Load(); n != 1 {
		t.Errorf("the counter ran %d times, want once", n)
	}
	if got := m.messages(); len(got) != 0 {
		t.Errorf("tests reached the master as results: %v", got)
	}
}
