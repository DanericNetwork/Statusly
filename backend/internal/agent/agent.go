// Package agent is "statusly agent": the side of an agent that runs on
// another server and checks monitors for the master. It enrolls once with
// a one-time token (Enroll), then runs (Run): it long-polls the master for
// the monitors it runs, checks them on its own schedule with the same
// checkers as the master (internal/check), applies the same state machine
// (internal/check/state), and sends the results back in numbered batches.
//
// The agent keeps working while the master is unreachable. Results wait in
// the buffer (internal/agent/buffer) until the master acks them, and the
// last config is kept there too, so checks go on after a restart without
// the master. When an admin allows it, the agent also sends alerts itself
// once the master has been unreachable for a while (local.go), through
// the channels its config carries, kept sealed in the buffer.
//
// Every call goes out from the agent; it never listens on a port, so it
// can sit behind NAT. Docker's health check reads a heartbeat file instead
// (Healthcheck). The package imports no database code.
package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultStateDir is where the agent keeps its credential, buffer and
// heartbeat when STATUSLY_AGENT_STATE_DIR is unset.
const DefaultStateDir = "/var/lib/statusly-agent"

// The files in the state directory.
const (
	credentialFile = "credential.json" //nolint:gosec // a file name, not a credential
	bufferFile     = "buffer.db"
	heartbeatFile  = "heartbeat"
)

const (
	// heartbeatEvery is how often Run writes the heartbeat file.
	heartbeatEvery = 15 * time.Second
	// heartbeatMaxAge is how old the heartbeat may be before Healthcheck
	// calls the agent unhealthy: a few missed beats.
	heartbeatMaxAge = 4 * heartbeatEvery
)

// writeFile writes data to path with mode 0600 through a temporary file in
// the same directory, so a crash never leaves half a file.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// writeHeartbeat records that the run loop is alive.
func writeHeartbeat(dir string, now time.Time) error {
	return writeFile(filepath.Join(dir, heartbeatFile), []byte(now.UTC().Format(time.RFC3339Nano)))
}

// errNoHeartbeat means no agent has run with this state directory.
var errNoHeartbeat = errors.New("no heartbeat: the agent isn't running")

// Healthcheck reports whether "statusly agent run" is alive in the state
// directory dir: its heartbeat must be younger than heartbeatMaxAge. It
// says nothing about the master, since the agent goes on checking while
// the master is unreachable.
func Healthcheck(dir string, now time.Time) error {
	raw, err := os.ReadFile(filepath.Join(dir, heartbeatFile)) //nolint:gosec // the agent's own state directory
	if errors.Is(err, os.ErrNotExist) {
		return errNoHeartbeat
	}
	if err != nil {
		return err
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw)))
	if err != nil {
		return fmt.Errorf("unreadable heartbeat: %w", err)
	}
	if age := now.Sub(at); age > heartbeatMaxAge {
		return fmt.Errorf("the last heartbeat is %s old", age.Round(time.Second))
	}
	return nil
}
