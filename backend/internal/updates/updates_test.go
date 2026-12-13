package updates

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

func TestCompare(t *testing.T) {
	ordered := []string{"v0.9.0", "v1.0.0-alpha", "v1.0.0-alpha.1", "v1.0.0-alpha.beta", "v1.0.0-beta.2", "v1.0.0-beta.11", "v1.0.0-rc.1", "v1.0.0", "1.0.1", "v1.2.0", "v1.10.0", "v2.0.0+build.5"}
	for i := range ordered {
		for j := range ordered {
			a, ok := parseVersion(ordered[i])
			if !ok {
				t.Fatalf("parseVersion(%q) failed", ordered[i])
			}
			b, _ := parseVersion(ordered[j])
			if got, want := compare(a, b), sign(i-j); got != want {
				t.Errorf("compare(%s, %s) = %d, want %d", ordered[i], ordered[j], got, want)
			}
		}
	}
}

func TestParseVersionRefuses(t *testing.T) {
	for _, s := range []string{"", "dev", "v1", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.x", "v1.2.3-", "v1.2.3-rc..1"} {
		if _, ok := parseVersion(s); ok {
			t.Errorf("parseVersion(%q) succeeded", s)
		}
	}
}

// github serves a release list and counts the calls.
func github(t *testing.T, releases []githubRelease) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/repos/"+Repo+"/releases" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if ua := r.Header.Get("User-Agent"); len(ua) < 10 || ua[:9] != "Statusly/" {
			t.Errorf("User-Agent = %q", ua)
		}
		_ = json.NewEncoder(w).Encode(releases)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newService(api, version string, agents ...store.Agent) *Service {
	return New(Config{
		Version: version,
		API:     api,
		Agents:  func(context.Context) ([]store.Agent, error) { return agents, nil },
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

var sample = []githubRelease{
	{TagName: "v1.3.0-rc.1", Body: "next", Prerelease: true},
	{TagName: "v1.2.0", Name: "Statusly 1.2", Body: "## New\n- updates page", HTMLURL: "https://example.com/v1.2.0"},
	{TagName: "draft", Draft: true},
	{TagName: "v1.1.1", Body: "fixes"},
	{TagName: "v1.1.0", Body: "older"},
	{TagName: "v1.0.0", Body: "first"},
}

func TestStatusReportsUpdateAndChangelog(t *testing.T) {
	srv, _ := github(t, sample)
	s := newService(srv.URL, "v1.1.0",
		store.Agent{ID: 1, Name: "builtin", Status: "online", Builtin: true, Version: "v1.1.0"},
		store.Agent{ID: 2, Name: "old", Status: "online", Version: "v1.0.0"},
		store.Agent{ID: 3, Name: "new", Status: "offline", Version: "v1.2.0"},
		store.Agent{ID: 4, Name: "pending", Status: "pending"},
		store.Agent{ID: 5, Name: "branch", Status: "online", Version: "dev"},
	)
	st, err := s.Status(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !st.UpdateAvailable || st.Latest == nil || st.Latest.Tag != "v1.2.0" || st.Latest.Name != "Statusly 1.2" {
		t.Fatalf("latest = %+v, update = %v", st.Latest, st.UpdateAvailable)
	}
	if !st.CurrentRelease || st.CheckedAt == nil || st.CheckError != "" {
		t.Errorf("status = %+v", st)
	}
	var tags []string
	for _, r := range st.Changelog {
		tags = append(tags, r.Tag)
	}
	if len(tags) != 2 || tags[0] != "v1.2.0" || tags[1] != "v1.1.1" {
		t.Errorf("changelog = %v, want v1.2.0, v1.1.1", tags)
	}
	if st.Target != "v1.2.0" {
		t.Errorf("target = %q", st.Target)
	}
	want := map[int64]bool{1: true, 2: true, 3: false, 4: false, 5: false}
	for _, a := range st.Agents {
		if a.Outdated != want[a.ID] {
			t.Errorf("agent %s outdated = %v", a.Name, a.Outdated)
		}
	}
	if st.OutdatedAgents != 2 {
		t.Errorf("outdated agents = %d", st.OutdatedAgents)
	}
}

func TestStatusUpToDate(t *testing.T) {
	srv, _ := github(t, sample)
	s := newService(srv.URL, "v1.2.0")
	st, err := s.Status(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if st.UpdateAvailable || len(st.Changelog) != 0 {
		t.Errorf("update = %v, changelog = %v", st.UpdateAvailable, st.Changelog)
	}
}

func TestStatusDevBuild(t *testing.T) {
	srv, _ := github(t, sample)
	s := newService(srv.URL, "dev", store.Agent{ID: 1, Version: "v1.1.0"})
	st, err := s.Status(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if st.CurrentRelease || st.UpdateAvailable {
		t.Errorf("current release = %v, update = %v", st.CurrentRelease, st.UpdateAvailable)
	}
	if len(st.Changelog) != 1 || st.Changelog[0].Tag != "v1.2.0" {
		t.Errorf("changelog = %v", st.Changelog)
	}
	if !st.Agents[0].Outdated {
		t.Error("agent on v1.1.0 not outdated against v1.2.0")
	}
}

func TestStatusCheckOff(t *testing.T) {
	srv, calls := github(t, sample)
	s := newService(srv.URL, "v1.1.0",
		store.Agent{ID: 1, Version: "v1.0.0"},
		store.Agent{ID: 2, Version: "v1.1.0"},
	)
	s.cfg.Enabled = func() bool { return false }
	st, err := s.Status(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Errorf("GitHub called %d times with the check off", calls.Load())
	}
	if st.CheckEnabled || st.Latest != nil || st.Target != "v1.1.0" {
		t.Errorf("status = %+v", st)
	}
	// Agents are still compared with the master.
	if !st.Agents[0].Outdated || st.Agents[1].Outdated {
		t.Errorf("agents = %+v", st.Agents)
	}
}

func TestStatusCachesAnswer(t *testing.T) {
	srv, calls := github(t, sample)
	s := newService(srv.URL, "v1.1.0")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	check := func(force bool, wantCalls int32) {
		t.Helper()
		if _, err := s.Status(context.Background(), force); err != nil {
			t.Fatal(err)
		}
		if got := calls.Load(); got != wantCalls {
			t.Fatalf("calls = %d, want %d", got, wantCalls)
		}
	}
	check(false, 1)
	check(false, 1) // kept
	check(true, 1)  // forced, but too soon
	now = now.Add(forceEvery)
	check(true, 2) // forced
	now = now.Add(checkEvery - time.Second)
	check(false, 2)
	now = now.Add(time.Second)
	check(false, 3) // stale
}

func TestStatusReportsFailure(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if fail.Load() {
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(sample)
	}))
	t.Cleanup(srv.Close)
	s := newService(srv.URL, "v1.1.0")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	st, err := s.Status(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if st.CheckError == "" || st.Latest != nil || st.CheckedAt != nil {
		t.Errorf("status = %+v", st)
	}
	fail.Store(false)
	now = now.Add(retryEvery - time.Second)
	if _, err := s.Status(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("retried after %v", retryEvery-time.Second)
	}
	now = now.Add(time.Second)
	st, err = s.Status(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if st.CheckError != "" || st.Latest == nil {
		t.Errorf("after retry: %+v", st)
	}
}
