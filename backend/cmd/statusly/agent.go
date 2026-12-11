package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/dnscheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pingcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/tcpcheck"
)

const agentUsage = `Usage: statusly agent <command>

Commands:
  enroll --master <url> --token <token>
               trade a one-time enrollment token for this agent's credential
  run          check the monitors the master gives this agent, until SIGTERM
  healthcheck  exit 0 while "agent run" is alive, else 1

Settings (environment):
  STATUSLY_AGENT_STATE_DIR   credential, result buffer and heartbeat
                             (default /var/lib/statusly-agent)
  STATUSLY_AGENT_BUFFER_DAYS keep results at most this many days while the
                             master is unreachable (default 7)
  STATUSLY_AGENT_BUFFER_MB   keep at most this many MB of results (default 200)
  DOCKER_HOST                the Docker that docker monitors check:
                             unix:///path/to/docker.sock or tcp://host:port
                             (default unix:///var/run/docker.sock)
  LOG_LEVEL                  debug, info, warn or error (default info)
`

// usageError is a command line that can't run; it exits with 2 and the
// usage.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// checkTypes holds the monitor types that both the master and agents
// check. A monitor of a type that isn't registered is refused with 422 on
// the master, and checked as down on an agent. The agent-only docker type
// is registered next to these, since each side builds it differently.
func checkTypes() *check.Registry {
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New(version))
	checks.Register(tcpcheck.Type, tcpcheck.New())
	checks.Register(pingcheck.Type, pingcheck.New())
	checks.Register(dnscheck.Type, dnscheck.New())
	return checks
}

// agentCommand runs "statusly agent <command>".
func agentCommand(args []string, logger *slog.Logger, getenv func(string) string, stdout io.Writer) error {
	if len(args) == 0 {
		return &usageError{msg: "agent: name a command"}
	}
	dir := getenv("STATUSLY_AGENT_STATE_DIR")
	if dir == "" {
		dir = agent.DefaultStateDir
	}
	switch args[0] {
	case "enroll":
		return agentEnroll(args[1:], dir, logger, stdout)
	case "run":
		if len(args) > 1 {
			return &usageError{msg: "agent run takes no arguments"}
		}
		limits, err := bufferLimits(getenv)
		if err != nil {
			return err
		}
		docker, err := dockercheck.New(getenv("DOCKER_HOST"))
		if err != nil {
			return err
		}
		checks := checkTypes()
		checks.Register(dockercheck.Type, docker)
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		return agent.Run(ctx, agent.Options{
			StateDir: dir, Version: version, Checks: checks, Limits: limits, Logger: logger,
			Containers: docker.Containers,
		})
	case "healthcheck":
		return agent.Healthcheck(dir, time.Now())
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, agentUsage)
		return nil
	default:
		return &usageError{msg: fmt.Sprintf("agent: unknown command %q", args[0])}
	}
}

func agentEnroll(args []string, dir string, logger *slog.Logger, stdout io.Writer) error {
	fs := flag.NewFlagSet("agent enroll", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	master := fs.String("master", "", "the master's URL")
	token := fs.String("token", "", "the one-time enrollment token")
	if err := fs.Parse(args); err != nil {
		return &usageError{msg: "agent enroll: " + err.Error()}
	}
	if fs.NArg() > 0 {
		return &usageError{msg: fmt.Sprintf("agent enroll: unexpected argument %q", fs.Arg(0))}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	a, err := agent.Enroll(ctx, agent.EnrollOptions{
		StateDir: dir, Master: *master, Token: *token, Version: version, Logger: logger,
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Enrolled as agent %q (id %d). Start it with: statusly agent run\n", a.Name, a.ID)
	return nil
}

// bufferLimits reads the buffer's limits from the environment.
func bufferLimits(getenv func(string) string) (buffer.Limits, error) {
	days, err := positiveInt(getenv, "STATUSLY_AGENT_BUFFER_DAYS", int(buffer.DefaultMaxAge/(24*time.Hour)))
	if err != nil {
		return buffer.Limits{}, err
	}
	mb, err := positiveInt(getenv, "STATUSLY_AGENT_BUFFER_MB", buffer.DefaultMaxBytes>>20)
	if err != nil {
		return buffer.Limits{}, err
	}
	return buffer.Limits{MaxAge: time.Duration(days) * 24 * time.Hour, MaxBytes: int64(mb) << 20}, nil
}

func positiveInt(getenv func(string) string, name string, def int) (int, error) {
	raw := getenv(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, &usageError{msg: fmt.Sprintf("%s %q: use a whole number of at least 1", name, raw)}
	}
	return n, nil
}

// writeUsageError prints a usage error with the usage that fits it, and
// reports whether err was one.
func writeUsageError(err error, command string, stderr io.Writer) bool {
	ue, ok := errors.AsType[*usageError](err)
	if !ok {
		return false
	}
	text := usage
	if command == "agent" {
		text = agentUsage
	}
	_, _ = fmt.Fprintf(stderr, "%s\n\n%s", ue.msg, text)
	return true
}
