// Package updates tells admins whether a newer Statusly release is out:
// the version this server runs, the newest release on GitHub with the
// release notes of every release since, and which agents run an older
// version than they should.
//
// The master asks GitHub's releases API, and only when an admin looks:
// the answer is kept for checkEvery, a failure for retryEvery. With the
// update_check setting off it never asks, and still compares the agents
// with the master.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// Repo is where releases are published (see .github/workflows/release.yml).
	Repo = "DanericNetwork/Statusly"
	// RepoURL is the repository's page, for links to every release.
	RepoURL = "https://github.com/" + Repo

	defaultAPI = "https://api.github.com"

	// checkEvery is how long an answer from GitHub is kept. Unauthenticated
	// calls are limited to 60 an hour per address, so this stays far below.
	checkEvery = 6 * time.Hour
	// retryEvery is how long a failed check is kept before the next try.
	retryEvery = 15 * time.Minute
	// forceEvery bounds "Check now": at most one call to GitHub this often.
	forceEvery = 30 * time.Second
	// fetchTimeout bounds one call to GitHub, which an admin waits for.
	fetchTimeout = 10 * time.Second
	// maxBody bounds GitHub's answer: 30 releases with their notes.
	maxBody = 4 << 20
	// maxChangelog bounds the releases shown since the running version.
	maxChangelog = 20
)

// Release is one published release.
type Release struct {
	Tag         string    `json:"tag"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
	Prerelease  bool      `json:"prerelease"`
}

// Agent is one agent and whether it runs an older version than it should.
type Agent struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Builtin bool   `json:"builtin"`
	// Version is "" until the agent enrolls.
	Version  string `json:"version"`
	Outdated bool   `json:"outdated"`
}

// Status is the answer to GET /api/admin/updates.
type Status struct {
	// Current is the version this server runs; "dev" for a build that
	// isn't a release, which CurrentRelease reports.
	Current        string `json:"current"`
	CurrentRelease bool   `json:"current_release"`
	// CheckEnabled is the update_check setting.
	CheckEnabled bool `json:"check_enabled"`
	// Latest is the newest full release; nil before a check succeeded.
	Latest          *Release   `json:"latest"`
	UpdateAvailable bool       `json:"update_available"`
	CheckedAt       *time.Time `json:"checked_at"`
	// CheckError is why the last check failed; "" when it worked.
	CheckError string `json:"check_error"`
	// Changelog is every full release newer than Current, newest first;
	// just the latest one when Current isn't a release.
	Changelog []Release `json:"changelog"`
	// Target is the version agents should run: the newest of Latest and
	// Current. "" when neither is a release.
	Target         string  `json:"target"`
	Agents         []Agent `json:"agents"`
	OutdatedAgents int     `json:"outdated_agents"`
	RepoURL        string  `json:"repo_url"`
}

// Config is what the service needs.
type Config struct {
	// Version is the version this server runs.
	Version string
	// Enabled is the update_check setting. Nil means on.
	Enabled func() bool
	// Agents lists the agents.
	Agents func(ctx context.Context) ([]store.Agent, error)
	// API is GitHub's API address; "" is the real one. Tests set it.
	API string
	// HTTPClient makes the call to GitHub. Nil means a plain client.
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Service answers the update status and keeps GitHub's last answer.
type Service struct {
	cfg Config
	log *slog.Logger
	now func() time.Time

	// fetching serializes calls to GitHub, so admins who open the page at
	// once wait for one answer.
	fetching sync.Mutex
	mu       sync.Mutex
	releases []Release
	tried    time.Time // the last call to GitHub, worked or not
	checked  time.Time // the last call that worked
	err      string
}

// New returns the service.
func New(cfg Config) *Service {
	if cfg.API == "" {
		cfg.API = defaultAPI
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: fetchTimeout}
	}
	if cfg.Enabled == nil {
		cfg.Enabled = func() bool { return true }
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Service{cfg: cfg, log: log, now: time.Now}
}

// Status checks GitHub if the last answer is stale, or if force is set and
// the last call is more than forceEvery ago, and reports the status.
func (s *Service) Status(ctx context.Context, force bool) (Status, error) {
	enabled := s.cfg.Enabled()
	if enabled {
		s.refresh(ctx, force)
	}
	agents, err := s.cfg.Agents(ctx)
	if err != nil {
		return Status{}, fmt.Errorf("list agents: %w", err)
	}

	s.mu.Lock()
	releases, checked, checkErr := s.releases, s.checked, s.err
	s.mu.Unlock()

	st := Status{
		Current:      s.cfg.Version,
		CheckEnabled: enabled,
		Changelog:    []Release{},
		Agents:       make([]Agent, 0, len(agents)),
		RepoURL:      RepoURL,
	}
	current, currentOK := parseVersion(s.cfg.Version)
	st.CurrentRelease = currentOK
	target, targetOK := current, currentOK

	if enabled {
		st.CheckError = checkErr
		if !checked.IsZero() {
			st.CheckedAt = &checked
		}
		if latest, ok := latestRelease(releases); ok {
			st.Latest = &latest
			lv, _ := parseVersion(latest.Tag)
			if currentOK {
				st.UpdateAvailable = compare(current, lv) < 0
				st.Changelog = since(releases, current)
			} else {
				st.Changelog = []Release{latest}
			}
			if !targetOK || compare(target, lv) < 0 {
				target, targetOK = lv, true
			}
		}
	}
	if targetOK {
		st.Target = format(target)
	}

	for _, a := range agents {
		agent := Agent{ID: a.ID, Name: a.Name, Status: a.Status, Builtin: a.Builtin, Version: a.Version}
		agent.Outdated = targetOK && olderThan(a.Version, target)
		if agent.Outdated {
			st.OutdatedAgents++
		}
		st.Agents = append(st.Agents, agent)
	}
	return st, nil
}

// refresh calls GitHub when the kept answer is stale.
func (s *Service) refresh(ctx context.Context, force bool) {
	s.fetching.Lock()
	defer s.fetching.Unlock()
	if !s.due(force) {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	releases, err := s.fetch(ctx)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.tried = now
	if err != nil {
		s.log.WarnContext(ctx, "update check failed", "error", err)
		s.err = "Couldn't reach GitHub to check for updates."
		return
	}
	s.releases, s.checked, s.err = releases, now, ""
}

func (s *Service) due(force bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tried.IsZero() {
		return true
	}
	age := s.now().Sub(s.tried)
	switch {
	case force:
		return age >= forceEvery
	case s.err != "":
		return age >= retryEvery
	default:
		return age >= checkEvery
	}
}

// githubRelease is the part of GitHub's release object used here.
type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
}

// fetch lists the published releases whose tag is a version.
func (s *Service) fetch(ctx context.Context) ([]Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.API+"/repos/"+Repo+"/releases?per_page=30", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Statusly/"+s.cfg.Version)
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github answered %s", resp.Status)
	}
	var list []githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&list); err != nil {
		return nil, fmt.Errorf("read releases: %w", err)
	}
	releases := make([]Release, 0, len(list))
	for _, r := range list {
		if r.Draft {
			continue
		}
		if _, ok := parseVersion(r.TagName); !ok {
			continue
		}
		name := r.Name
		if name == "" {
			name = r.TagName
		}
		releases = append(releases, Release{
			Tag: r.TagName, Name: name, Notes: r.Body, URL: r.HTMLURL,
			PublishedAt: r.PublishedAt, Prerelease: r.Prerelease,
		})
	}
	if len(releases) == 0 && len(list) > 0 {
		return nil, errors.New("no release has a version tag")
	}
	return releases, nil
}

// latestRelease is the newest full release, as releases/latest picks it:
// pre-releases are left out, as the install script leaves them out.
func latestRelease(releases []Release) (Release, bool) {
	var best Release
	var bestV semver
	found := false
	for _, r := range releases {
		v, ok := parseVersion(r.Tag)
		if !ok || r.Prerelease {
			continue
		}
		if !found || compare(v, bestV) > 0 {
			best, bestV, found = r, v, true
		}
	}
	return best, found
}

// since is every full release newer than current, newest first.
func since(releases []Release, current semver) []Release {
	out := []Release{}
	for _, r := range releases {
		v, ok := parseVersion(r.Tag)
		if ok && !r.Prerelease && compare(v, current) > 0 {
			out = append(out, r)
		}
	}
	sortNewestFirst(out)
	if len(out) > maxChangelog {
		out = out[:maxChangelog]
	}
	return out
}

func sortNewestFirst(rs []Release) {
	slices.SortStableFunc(rs, func(a, b Release) int {
		av, _ := parseVersion(a.Tag)
		bv, _ := parseVersion(b.Tag)
		return compare(bv, av)
	})
}

// format writes a version as a release tag.
func format(v semver) string {
	s := fmt.Sprintf("v%d.%d.%d", v.major, v.minor, v.patch)
	for i, id := range v.pre {
		if i == 0 {
			s += "-" + id
		} else {
			s += "." + id
		}
	}
	return s
}
