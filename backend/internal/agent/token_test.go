package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// A master that knows one unused token, "t1", and the credential it gives.
func tokenMaster(t *testing.T) (url string, enrolls, polls *atomic.Int32) {
	t.Helper()
	enrolls, polls = new(atomic.Int32), new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+agentapi.EnrollPath, func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != "t1" || enrolls.Add(1) > 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(agentapi.Enrolled{Agent: agentapi.Agent{ID: 3, Name: "Pod"}, Credential: "c1"})
	})
	mux.HandleFunc("GET "+agentapi.ConfigPath, func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != "c1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		polls.Add(1)
		time.Sleep(20 * time.Millisecond)
		_ = json.NewEncoder(w).Encode(agentapi.Config{Revision: "r1"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, enrolls, polls
}

func TestRunWithTokenEnrollsOnce(t *testing.T) {
	url, enrolls, polls := tokenMaster(t)
	dir := t.TempDir()
	// Twice, as a pod that restarts with the same token.
	for start := range 2 {
		before := polls.Load()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- RunWithToken(ctx, Options{
				StateDir: dir, Version: "test", Checks: check.NewRegistry(), Logger: discard, PollWait: 50 * time.Millisecond,
			}, url, "t1")
		}()
		waitFor(t, "polls with the credential", func() bool { return polls.Load() > before })
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("start %d: %v", start, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the agent didn't stop")
		}
	}
	if n := enrolls.Load(); n != 1 {
		t.Errorf("enrolled %d times, want 1", n)
	}
}

// A revoked credential and a used token end the run, with both reasons.
func TestRunWithTokenEndsOnAUsedToken(t *testing.T) {
	url, _, _ := tokenMaster(t)
	err := RunWithToken(t.Context(), Options{
		StateDir: enrolledDir(t, url), Version: "test", Checks: check.NewRegistry(), Logger: discard,
	}, url, "used")
	if !errors.Is(err, errUnauthorized) || !strings.Contains(err.Error(), "enrollment token") {
		t.Errorf("run: %v", err)
	}
}
