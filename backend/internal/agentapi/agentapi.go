// Package agentapi is the wire format of the /api/agent/v1 routes: what an
// agent and the master send each other. The master (internal/agents) serves
// it and the agent (internal/agent) calls it, so both build on these types
// and can't drift apart.
//
// The package imports no database code, so the agent can use it without
// Postgres.
package agentapi

import (
	"encoding/json"
	"strings"
	"time"
)

// The routes, under the master's URL.
const (
	EnrollPath     = "/api/agent/v1/enroll"
	MePath         = "/api/agent/v1/me"
	ConfigPath     = "/api/agent/v1/config"
	ResultsPath    = "/api/agent/v1/results"
	ContainersPath = "/api/agent/v1/containers"
	// TestsPath is the long poll for tests; a test's result goes to
	// TestsPath + "/{id}".
	TestsPath = "/api/agent/v1/tests"
)

const (
	// PollInterval is the longest a config poll waits for a change
	// (?wait=), so an agent that runs calls at least this often.
	PollInterval = time.Minute
	// MaxBatch is the most results one batch may carry.
	MaxBatch = 500
	// MaxContainers is the most container names one report may carry.
	MaxContainers = 1000
	// MaxContainerName is the longest container name a report may carry.
	MaxContainerName = 255
	// MaxBatchBytes bounds the result JSON one new batch carries. Server
	// results carry metrics and are much bigger than others, so 500 of
	// them could pass the master's limit on a request body. A batch holds
	// at least one result, whatever its size.
	MaxBatchBytes = 512 << 10
)

// Report is what an agent says about itself when it enrolls: the body of
// POST /api/agent/v1/enroll.
type Report struct {
	Version  string `json:"version"`
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
}

// Agent is an agent as the agent routes name it.
type Agent struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Enrolled is the answer of POST /api/agent/v1/enroll: the agent and its
// long-lived credential, which is never shown again.
type Enrolled struct {
	Agent      Agent  `json:"agent"`
	Credential string `json:"credential"`
	// Identity names the instance and its public key, which the agent
	// keeps to check a move later. A master older than the key leaves it
	// out.
	Identity *Identity `json:"identity,omitempty"`
}

// Me is the answer of GET /api/agent/v1/me.
type Me struct {
	Agent Agent `json:"agent"`
}

// Config is the answer of GET /api/agent/v1/config: the monitors an agent
// runs, the maintenance windows that cover them and, when the agent may
// send alerts itself, what it needs for that. Revision changes exactly when
// any of it does; it is also the ETag.
type Config struct {
	Revision    string              `json:"revision"`
	Monitors    []Monitor           `json:"monitors"`
	Maintenance []MaintenanceWindow `json:"maintenance"`
	// LocalAlerts is nil unless an admin turned local alerts on for this
	// agent and the config travels over TLS.
	LocalAlerts *LocalAlerts `json:"local_alerts"`
	// LocalAlertsWithheld says why LocalAlerts is nil although local
	// alerts are on, such as a call over plain http; "" otherwise.
	LocalAlertsWithheld string `json:"local_alerts_withheld,omitempty"`
}

// Monitor is a monitor as an agent gets it: what to check and how, with
// its secrets in the clear, since the agent checks with them. Locations is
// how many locations the monitor runs from, this agent included: with more
// than one, an alert the agent sends itself says it is the agent's view
// only.
type Monitor struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Config          json.RawMessage `json:"config"`
	IntervalSeconds int32           `json:"interval_seconds"`
	TimeoutSeconds  int32           `json:"timeout_seconds"`
	Retries         int32           `json:"retries"`
	Locations       int32           `json:"locations"`
}

// MaintenanceWindow is an enabled maintenance window, in effect or still
// to come, that covers some of the agent's monitors: its rule, which the
// agent applies with internal/maintenance/schedule, as the master does.
type MaintenanceWindow struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	// Recurrence is "once", "daily", "weekly" or "monthly".
	Recurrence string `json:"recurrence"`
	// StartsAt is a wall-clock time in TimeZone, as 2006-01-02T15:04:05.
	StartsAt        string `json:"starts_at"`
	DurationMinutes int32  `json:"duration_minutes"`
	// Weekdays (0 is Sunday) are the days a weekly window runs on.
	Weekdays []int32 `json:"weekdays"`
	// DayOfMonth is the day a monthly window runs on, else 0.
	DayOfMonth int32  `json:"day_of_month"`
	TimeZone   string `json:"time_zone"`
	// EndedOccurrence is the start of an occurrence ended early, which no
	// longer counts, or nil.
	EndedOccurrence *time.Time `json:"ended_occurrence"`
	// MonitorIDs are the agent's monitors the window covers.
	MonitorIDs []int64 `json:"monitor_ids"`
}

// LocalAlerts is what an agent needs to send alerts itself while it can't
// reach the master: the channels an admin picked for it, with their
// secrets in the clear, and the settings their types need. The agent keeps
// it encrypted (see internal/agent).
type LocalAlerts struct {
	// Agent is the agent as its alerts name it, kept up to date when an
	// admin renames it.
	Agent    Agent     `json:"agent"`
	Site     Site      `json:"site"`
	Channels []Channel `json:"channels"`
	// SMTP is set only when one of the channels is an email channel.
	SMTP *SMTP `json:"smtp,omitempty"`
	// WebPush is set only when one of the channels is a webpush channel.
	WebPush *WebPush `json:"webpush,omitempty"`
}

// Site is what rendering a message needs to know about the site.
type Site struct {
	Name string `json:"name"`
	// Language is the site's default language: "nl", "en" or "de".
	Language  string `json:"language"`
	PublicURL string `json:"public_url"`
	// TimeZone is the site's time zone, such as "Europe/Amsterdam".
	TimeZone string `json:"time_zone"`
}

// Channel is an enabled notification channel the agent may alert through.
// Config is the channel type's config with its secrets in the clear.
type Channel struct {
	ID     int64           `json:"id"`
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Config json.RawMessage `json:"config"`
	// MonitorIDs are the agent's monitors whose alerts go to this
	// channel.
	MonitorIDs []int64 `json:"monitor_ids"`
	// Subscriptions are the devices a webpush channel sends to.
	Subscriptions []PushSubscription `json:"subscriptions,omitempty"`
}

// SMTP is the site's mail server, for email channels.
type SMTP struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	// Security is "starttls", "tls" or "none".
	Security string `json:"security"`
}

// WebPush is the site's VAPID key pair, for webpush channels.
type WebPush struct {
	PrivateKey string `json:"private_key"`
	Subject    string `json:"subject"`
}

// PushSubscription is one device a webpush channel sends to.
type PushSubscription struct {
	ID       int64  `json:"id"`
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Batch is the body of POST /api/agent/v1/results.
type Batch struct {
	// Seq numbers the agent's batches, from 1 up. A batch is stored once:
	// one whose seq is not above the newest stored one is a resend.
	Seq     int64    `json:"seq"`
	Results []Result `json:"results"`
}

// Result is one check an agent ran. Status is "up" or "down"; LatencyMs
// is nil when the check measured none. NotifiedLocally says the agent
// already sent the alert of the change this result makes, because it
// couldn't reach the master at the time. Metrics is what the check
// measured besides its status (check.Result.Metrics); only server
// monitors send it.
type Result struct {
	MonitorID       int64           `json:"monitor_id"`
	CheckedAt       time.Time       `json:"checked_at"`
	Status          string          `json:"status"`
	LatencyMs       *int32          `json:"latency_ms"`
	Message         string          `json:"message"`
	NotifiedLocally bool            `json:"notified_locally"`
	Metrics         json.RawMessage `json:"metrics,omitempty"`
}

// Ack is the answer of POST /api/agent/v1/results: the highest batch
// number stored. The agent can drop every batch up to it.
type Ack struct {
	AckedSeq int64 `json:"acked_seq"`
}

// Containers is the body of PUT /api/agent/v1/containers: the names of the
// Docker containers on the agent's host, running or not, for the monitor
// editor to offer. Error says why the agent couldn't list them, such as no
// access to the Docker socket; Names is empty then.
type Containers struct {
	Names []string `json:"names"`
	Error string   `json:"error"`
}

// Tests is the answer of GET /api/agent/v1/tests: the tests queued for the
// agent, each handed out once. It is empty when none came within the wait.
type Tests struct {
	Tests []Test `json:"tests"`
}

// Test is a check to run once from a monitor draft, which someone in the
// monitor editor waits for: the agent runs it at once and posts a
// TestResult to TestsPath + "/{id}". Config has its secrets in the clear.
type Test struct {
	ID             int64           `json:"id"`
	Type           string          `json:"type"`
	Config         json.RawMessage `json:"config"`
	TimeoutSeconds int32           `json:"timeout_seconds"`
}

// TestResult is the body of POST /api/agent/v1/tests/{id}: what a test
// found. Status is "up" or "down"; LatencyMs is nil when the check measured
// none.
type TestResult struct {
	Status    string `json:"status"`
	LatencyMs *int32 `json:"latency_ms"`
	Message   string `json:"message"`
}

// userAgentProduct starts the User-Agent of every agent call.
const userAgentProduct = "statusly-agent/"

// UserAgent is the User-Agent an agent sends: "statusly-agent/<version>".
// The master reads the agent's version from it on every call, so an
// upgraded agent shows its new version without enrolling again.
func UserAgent(version string) string {
	return userAgentProduct + version
}

// VersionFrom reads the version out of an agent's User-Agent, if it is
// one.
func VersionFrom(userAgent string) (string, bool) {
	rest, ok := strings.CutPrefix(userAgent, userAgentProduct)
	if !ok {
		return "", false
	}
	version, _, _ := strings.Cut(rest, " ")
	return version, version != ""
}
