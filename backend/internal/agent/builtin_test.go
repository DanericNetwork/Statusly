package agent

import (
	"context"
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

// The built-in agent waits for the master's token, enrolls with it and
// runs; once the master refuses its credential, it waits for a new token.
func TestRunBuiltinEnrollsWithTheMastersToken(t *testing.T) {
	builtinWait = 20 * time.Millisecond
	t.Cleanup(func() { builtinWait = 5 * time.Second })

	var mu sync.Mutex
	refused := map[string]bool{}
	polled := map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agentapi.EnrollPath, func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token != "t1" && token != "t2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(agentapi.Enrolled{
			Agent: agentapi.Agent{ID: 9, Name: "Master server"}, Credential: "c" + token[1:],
		})
	})
	mux.HandleFunc("GET "+agentapi.ConfigPath, func(w http.ResponseWriter, r *http.Request) {
		credential := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		defer mu.Unlock()
		if refused[credential] || (credential != "c1" && credential != "c2") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		polled[credential]++
		if r.Header.Get("If-None-Match") == `"r1"` {
			time.Sleep(20 * time.Millisecond)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_ = json.NewEncoder(w).Encode(agentapi.Config{Revision: "r1"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- RunBuiltin(ctx, Options{
			StateDir: dir, Version: "test", Checks: check.NewRegistry(), Logger: discard, PollWait: 50 * time.Millisecond,
		}, srv.URL)
	}()

	waitFor(t, "a heartbeat while waiting for a token", func() bool { return Healthcheck(dir, time.Now()) == nil })
	if err := OfferBuiltinToken(dir, "t1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "polls with the first credential", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return polled["c1"] > 0
	})
	if BuiltinToken(dir) != "" {
		t.Error("the used token is still there")
	}
	if id, credential, ok, err := BuiltinCredential(dir); err != nil || !ok || id != 9 || credential != "c1" {
		t.Errorf("credential %d %q %v %v", id, credential, ok, err)
	}

	// Revoked: the agent waits for the next token.
	mu.Lock()
	refused["c1"] = true
	mu.Unlock()
	if err := OfferBuiltinToken(dir, "t2"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "polls with the second credential", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return polled["c2"] > 0
	})

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the agent didn't stop")
	}
}
