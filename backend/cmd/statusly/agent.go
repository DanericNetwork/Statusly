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
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/agent/buffer"
	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/dnscheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pingcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/tcpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/notify/gotify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/ntfy"
	"github.com/DanericNetwork/statusly/backend/internal/notify/slack"
	"github.com/DanericNetwork/statusly/backend/internal/notify/telegram"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
)

const agentUsage = `Usage: statusly agent <command>

Commands:
  enroll --master <url> --token <token>
               trade a one-time enrollment token for this agent's credential
  set-master <url>
               point this agent at its master's new address by hand, when
               the old master is gone before the agent followed it; the new
               master must prove it is the same instance
  run          check the monitors the master gives this agent, until SIGTERM
  healthcheck  exit 0 while "agent run" is alive, else 1

Settings (environment):
  STATUSLY_MASTER_URL        the master's URL for enroll when --master is left
                             out; once enrolled, the URL in the state
                             directory wins (the agent follows a move there)
  STATUSLY_AGENT_TOKEN       an enrollment token for run: it enrolls with
                             STATUSLY_MASTER_URL first when it has no
                             credential or the master refuses it
  STATUSLY_AGENT_STATE_DIR   credential, result buffer and heartbeat
                             (default /var/lib/statusly-agent)
  STATUSLY_AGENT_BUFFER_DAYS keep results at most this many days while the
                             master is unreachable (default 7)
  STATUSLY_AGENT_BUFFER_MB   keep at most this many MB of results (default 200)
  STATUSLY_AGENT_MASTER_GRACE
                             how long the master may be unreachable before
                             the agent sends its alerts itself, when an
                             admin allows it (default 2m, at least 90s)
  DOCKER_HOST                the Docker that docker monitors check:
                             unix:///path/to/docker.sock or tcp://host:port
                             (default unix:///var/run/docker.sock)
  HOST_PROC, HOST_ROOT       where the host's /proc and / are, for a server
                             monitor run in a container that has the host's
                             / mounted, such as with -v /:/host:ro,rslave:
                             HOST_PROC=/host/proc HOST_ROOT=/host
                             (default /proc and /)
  STATUSLY_AGENT_BUILTIN     true for the built-in agent in the master's own
                             compose file: "agent run" enrolls with the token
                             the master leaves in the state directory, which
                             the master shares, and again whenever the master
                             refuses the credential
  LOG_LEVEL                  debug, info, warn or error (default info)
`

// builtinEnv turns "agent run" into the built-in agent's.
const builtinEnv = "STATUSLY_AGENT_BUILTIN"

// hostHostname reads the host's name from its /etc/hostname under
// HOST_ROOT, "" when HOST_ROOT is unset or the file can't be read: a
// container's own name is its id, which says nothing on the agents page.
func hostHostname(getenv func(string) string) string {
	root := getenv("HOST_ROOT")
	if root == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(root, "etc", "hostname")) //nolint:gosec // the host's hostname file
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// usageError is a command line that can't run; it exits with 2 and the
// usage.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// checkTypes holds the monitor types that both the master and agents
// check. A monitor of a type that isn't registered is refused with 422 on
// the master, and checked as down on an agent. The server type only ever
// checks on an agent; getenv tells it where the host's /proc and / are.
// The agent-only docker type is registered next to these, since each side
// builds it differently.
func checkTypes(getenv func(string) string) *check.Registry {
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New(version))
	checks.Register(tcpcheck.Type, tcpcheck.New())
	checks.Register(pingcheck.Type, pingcheck.New())
	checks.Register(dnscheck.Type, dnscheck.New())
	checks.Register(servercheck.Type, servercheck.FromEnv(getenv))
	return checks
}

// alertTypes holds the notification channel types that need nothing but
// a channel's config, so the master and agents send them alike. serve adds
// email and webpush, which need the site's settings; an agent sets those
// up from the copy in its config.
func alertTypes() *notify.Registry {
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New(version))
	notifiers.Register(discord.Type, discord.New(version))
	notifiers.Register(slack.Type, slack.New(version))
	notifiers.Register(telegram.Type, telegram.New(version))
	notifiers.Register(ntfy.Type, ntfy.New(version))
	notifiers.Register(gotify.Type, gotify.New(version))
	return notifiers
}

// agentCommand runs "statusly agent <command>".
func agentCommand(args []string, logger *slog.Logger, getenv func(string) string, stdout io.Writer) error {
	var cmd string
	var rest []string
	if len(args) > 0 {
		cmd, rest = args[0], args[1:]
	}
	if cmd == "" {
		return &usageError{msg: "agent: name a command"}
	}
	dir := getenv("STATUSLY_AGENT_STATE_DIR")
	if dir == "" {
		dir = agent.DefaultStateDir
	}
	switch cmd {
	case "enroll":
		return agentEnroll(rest, dir, getenv(agent.MasterURLEnv), getenv("DOCKER_HOST"), logger, stdout)
	case "set-master":
		return agentSetMaster(rest, dir, logger, stdout)
	case "run":
		if len(rest) > 0 {
			return &usageError{msg: "agent run takes no arguments"}
		}
		limits, err := bufferLimits(getenv)
		if err != nil {
			return err
		}
		grace, err := masterGrace(getenv)
		if err != nil {
			return err
		}
		docker, err := dockercheck.New(getenv("DOCKER_HOST"))
		if err != nil {
			return err
		}
		checks := checkTypes(getenv)
		checks.Register(dockercheck.Type, docker)
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		opts := agent.Options{
			StateDir: dir, Version: version, Checks: checks, Limits: limits, Logger: logger,
			Containers: docker.Containers, Notifiers: alertTypes(), MasterGrace: grace,
			MasterEnv: getenv(agent.MasterURLEnv),
		}
		if getenv(builtinEnv) == "true" {
			master := getenv(agent.MasterURLEnv)
			if master == "" {
				return &usageError{msg: builtinEnv + " needs " + agent.MasterURLEnv + ": the master's URL on this host"}
			}
			opts.HostHostname = hostHostname(getenv)
			return agent.RunBuiltin(ctx, opts, master)
		}
		if token := strings.TrimSpace(getenv(agent.TokenEnv)); token != "" {
			master := getenv(agent.MasterURLEnv)
			if master == "" {
				return &usageError{msg: agent.TokenEnv + " needs " + agent.MasterURLEnv + ": the master's URL to enroll with"}
			}
			return agent.RunWithToken(ctx, opts, master, token)
		}
		return agent.Run(ctx, opts)
	case "healthcheck":
		return agent.Healthcheck(dir, time.Now())
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, agentUsage)
		return nil
	default:
		return &usageError{msg: fmt.Sprintf("agent: unknown command %q", cmd)}
	}
}

// startHint says how to start the agent once it is enrolled. In the
// compose file (DOCKER_HOST is its socket proxy) that is compose, which
// also starts the proxy for docker monitors; an old compose file still
// keeps the proxy behind the profile "docker".
func startHint(dockerHost string) string {
	if dockerHost != "" && dockercheck.ComposeProxy(dockerHost) {
		return "Start it with: docker compose --profile docker up -d " +
			"(docker-proxy, which docker monitors need, starts with it)"
	}
	return "Start it with: statusly agent run " +
		"(docker monitors read Docker at DOCKER_HOST, default unix:///var/run/docker.sock)"
}

func agentEnroll(args []string, dir, envMaster, dockerHost string, logger *slog.Logger, stdout io.Writer) error {
	fs := flag.NewFlagSet("agent enroll", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	master := fs.String("master", envMaster, "the master's URL")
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
	_, _ = fmt.Fprintf(stdout, "Enrolled as agent %q (id %d). %s\n", a.Name, a.ID, startHint(dockerHost))
	return nil
}

func agentSetMaster(args []string, dir string, logger *slog.Logger, stdout io.Writer) error {
	if len(args) != 1 {
		return &usageError{msg: "agent set-master takes the new master's URL"}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := agent.SetMaster(ctx, agent.SetMasterOptions{StateDir: dir, Master: args[0], Version: version, Logger: logger}); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "This agent now uses the master at %s. Restart \"statusly agent run\" to switch.\n", strings.TrimRight(strings.TrimSpace(args[0]), "/"))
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

// minMasterGrace is the shortest grace period: a config poll that waits
// for a change, as it does while nothing changes, answers only after
// agentapi.PollInterval, so a shorter grace would take a quiet master for
// an unreachable one.
const minMasterGrace = agentapi.PollInterval + 30*time.Second

// masterGrace reads STATUSLY_AGENT_MASTER_GRACE, a Go duration such as 2m.
func masterGrace(getenv func(string) string) (time.Duration, error) {
	raw := getenv("STATUSLY_AGENT_MASTER_GRACE")
	if raw == "" {
		return agent.DefaultMasterGrace, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < minMasterGrace {
		return 0, &usageError{msg: fmt.Sprintf("STATUSLY_AGENT_MASTER_GRACE %q: use a duration such as 2m, of at least %s", raw, minMasterGrace)}
	}
	return d, nil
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
