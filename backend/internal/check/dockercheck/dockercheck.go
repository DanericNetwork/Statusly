// Package dockercheck is the "docker" monitor type: is a container on the
// agent's host running, and healthy when the monitor asks for that. A
// check reads the container's state with GET /containers/{id}/json from
// the Docker Engine API, over the Docker socket or, with DOCKER_HOST set to
// tcp://host:port, over a socket proxy. The client is a small hand-written
// one; the Docker SDK would bring far more than one call needs.
//
// The type checks the host it runs on, so it is agent only
// (check.AgentOnly). The master registers it to validate configs, but
// never checks one.
package dockercheck

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the monitor type name the checker is registered under.
const Type = "docker"

// listTimeout bounds listing the containers for the master.
const listTimeout = 10 * time.Second

// Checker checks containers. It is safe for concurrent use.
type Checker struct {
	docker *client
}

// New returns the checker for the Docker that dockerHost names: a
// DOCKER_HOST value (see newClient), or "" for the local socket.
func New(dockerHost string) (*Checker, error) {
	c, err := newClient(dockerHost)
	if err != nil {
		return nil, err
	}
	return &Checker{docker: c}, nil
}

// AgentOnly marks the type as check.AgentOnly.
func (*Checker) AgentOnly() {}

// Validate checks a config; see Config for the settings.
func (*Checker) Validate(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Check reads the container's state once. It is up when the container is
// running, and, with RequireHealthy, Docker reports it healthy. The
// message gives the state, the health and the restart count either way,
// such as "running, healthy, 0 restarts".
func (c *Checker) Check(ctx context.Context, raw json.RawMessage) check.Result {
	cfg, err := parse(raw)
	if err != nil {
		return down(err.Error())
	}
	start := time.Now()
	var limit time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		limit = deadline.Sub(start)
	}
	ctr, err := c.docker.inspect(ctx, cfg.Container)
	switch {
	case errors.Is(err, errNoContainer):
		return down("no such container: " + cfg.Container)
	case err != nil:
		if reason := check.TimeoutReason(ctx, err, limit); reason != "" {
			return down("Docker didn't answer: " + reason)
		}
		return down(err.Error())
	}
	return judge(ctr, cfg.RequireHealthy)
}

// judge turns a container's state into a result.
func judge(ctr container, requireHealthy bool) check.Result {
	summary := describeState(ctr) + ", " + describeHealth(ctr) + ", " + restarts(ctr.RestartCount)
	if ctr.State.Status != "running" {
		return down("not running: " + summary)
	}
	if requireHealthy && health(ctr) != "healthy" {
		if last := lastOutput(ctr); last != "" {
			summary += "; last health check: " + last
		}
		return down("not healthy: " + summary)
	}
	return check.Result{Status: check.Up, Message: summary}
}

// health is the container's health status: starting, healthy, unhealthy,
// or "" without a health check.
func health(ctr container) string {
	if ctr.State.Health == nil || ctr.State.Health.Status == "none" {
		return ""
	}
	return ctr.State.Health.Status
}

// describeState names the container's state, with the exit code once it
// stopped, such as "exited (code 137, out of memory)".
func describeState(ctr container) string {
	s := ctr.State
	switch s.Status {
	case "":
		return "unknown state"
	case "exited", "dead":
		detail := "code " + strconv.Itoa(s.ExitCode)
		if s.OOMKilled {
			detail += ", out of memory"
		}
		if s.Error != "" {
			detail += ", " + s.Error
		}
		return s.Status + " (" + detail + ")"
	}
	return s.Status
}

func describeHealth(ctr container) string {
	switch h := health(ctr); h {
	case "":
		return "no health check"
	case "starting":
		return "health starting"
	default:
		return h
	}
}

func restarts(n int) string {
	if n == 1 {
		return "1 restart"
	}
	return strconv.Itoa(n) + " restarts"
}

// lastOutput is the first line of the newest health check's output.
func lastOutput(ctr container) string {
	if ctr.State.Health == nil || len(ctr.State.Health.Log) == 0 {
		return ""
	}
	out := strings.TrimSpace(ctr.State.Health.Log[len(ctr.State.Health.Log)-1].Output)
	line, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(line)
}

// Containers lists the names of every container on the host, running or
// not, sorted. The agent reports them to the master, so the monitor
// editor can offer them.
func (c *Checker) Containers(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	return c.docker.names(ctx)
}

func down(msg string) check.Result { return check.Result{Status: check.Down, Message: msg} }
