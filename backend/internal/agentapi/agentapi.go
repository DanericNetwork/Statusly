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
}

// Me is the answer of GET /api/agent/v1/me.
type Me struct {
	Agent Agent `json:"agent"`
}

// Config is the answer of GET /api/agent/v1/config: the monitors an agent
// runs. Revision changes exactly when the monitors do; it is also the
// ETag.
type Config struct {
	Revision string    `json:"revision"`
	Monitors []Monitor `json:"monitors"`
}

// Monitor is a monitor as an agent gets it: what to check and how, with
// its secrets in the clear, since the agent checks with them.
type Monitor struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Config          json.RawMessage `json:"config"`
	IntervalSeconds int32           `json:"interval_seconds"`
	TimeoutSeconds  int32           `json:"timeout_seconds"`
	Retries         int32           `json:"retries"`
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
// couldn't reach the master at the time.
type Result struct {
	MonitorID       int64     `json:"monitor_id"`
	CheckedAt       time.Time `json:"checked_at"`
	Status          string    `json:"status"`
	LatencyMs       *int32    `json:"latency_ms"`
	Message         string    `json:"message"`
	NotifiedLocally bool      `json:"notified_locally"`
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
