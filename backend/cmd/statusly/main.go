// Command statusly is the whole backend in one binary. Its subcommands are:
//
//	serve        run the API (default for the Docker image)
//	migrate      apply the database migrations and exit
//	healthcheck  call the local /healthz and exit 0 or 1
//
// The Docker image is distroless, with no shell or curl, so the container
// health check runs "statusly healthcheck" instead.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/server"
)

// version is set at build time with -ldflags "-X main.version=${VERSION}".
var version = "dev"

// defaultAddr is where serve listens and where healthcheck looks.
const defaultAddr = ":8080"

const usage = `Usage: statusly <command>

Commands:
  serve        run the API
  migrate      apply the database migrations and exit
  healthcheck  call the local /healthz and exit 0 or 1
  version      print the version

Settings (environment):
  DATABASE_URL  Postgres URL without the password (serve, migrate)
  PGPASSWORD    Postgres password (serve, migrate)
  LISTEN_ADDR   address to listen on (default :8080)
  LOG_LEVEL     debug, info, warn or error (default info)
`

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run is main without the process exit, so tests can call it.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}

	logger, err := newLogger(getenv("LOG_LEVEL"), stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	addr := getenv("LISTEN_ADDR")
	if addr == "" {
		addr = defaultAddr
	}

	switch args[0] {
	case "serve":
		err = serve(logger, addr, getenv)
	case "migrate":
		err = migrate(logger, getenv)
	case "healthcheck":
		err = healthcheck(addr)
	case "version":
		_, _ = fmt.Fprintln(stdout, version)
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		logger.Error(args[0]+" failed", "error", err)
		return 1
	}
	return 0
}

// newLogger builds the JSON logger. Logs go to stderr so stdout stays free for
// command output such as "version".
func newLogger(level string, w io.Writer) (*slog.Logger, error) {
	var l slog.Level
	if level != "" {
		if err := l.UnmarshalText([]byte(level)); err != nil {
			return nil, fmt.Errorf("LOG_LEVEL %q: use debug, info, warn or error", level)
		}
	}
	logger := slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l}))
	slog.SetDefault(logger)
	return logger, nil
}

// serve applies pending migrations, then runs the API until SIGTERM or
// SIGINT. The migrations run under an advisory lock, so backends that start
// together apply each one once.
func serve(logger *slog.Logger, addr string, getenv func(string) string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	pool, err := database.Open(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool, logger); err != nil {
		return err
	}

	srv := server.New(server.Config{
		Addr:    addr,
		Version: version,
		Logger:  logger,
		Ready:   pool.Ping,
	}, mergeRoutes())
	return srv.Run(ctx)
}

// mergeRoutes collects the routes of every area into one map for the server.
// Each area adds its own line to the list, for example items.Routes(a).
func mergeRoutes(areas ...map[string]http.Handler) map[string]http.Handler {
	all := map[string]http.Handler{}
	for _, area := range areas {
		maps.Copy(all, area)
	}
	return all
}

// migrate applies the pending database migrations and returns.
func migrate(logger *slog.Logger, getenv func(string) string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	pool, err := database.Open(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	return database.Migrate(ctx, pool, logger)
}

// healthcheckTimeout stays well below Docker's default health check timeout
// of 30 s, so a hung server is reported as unhealthy, not as timed out.
const healthcheckTimeout = 3 * time.Second

// healthcheck calls /healthz on the local server.
func healthcheck(addr string) error {
	url, err := healthzURL(addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("call %s: status %d", url, resp.StatusCode)
	}
	return nil
}

// healthzURL turns a listen address into the URL healthcheck calls. A listen
// address without a host (":8080") or with a wildcard host listens on every
// interface, so the loopback address reaches it.
func healthzURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("LISTEN_ADDR %q: %w", addr, err)
	}
	if port == "" {
		return "", errors.New("LISTEN_ADDR has no port")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}
