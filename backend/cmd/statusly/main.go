// Command statusly is the whole backend in one binary. Its subcommands are:
//
//	serve        run the API (default for the Docker image)
//	migrate      apply the database migrations and exit
//	check-db     check the schema and that APP_SECRET_KEY opens every secret
//	export       write the whole instance to one encrypted file (export.go)
//	import       restore an export file into an empty database (import.go)
//	healthcheck  call the local /healthz and exit 0 or 1
//	agent        run checks for a master on another server (agent.go)
//
// The Docker image is distroless, with no shell or curl, so the container
// health check runs "statusly healthcheck" (or "statusly agent
// healthcheck") instead.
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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/agents"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/display"
	"github.com/DanericNetwork/statusly/backend/internal/events"
	"github.com/DanericNetwork/statusly/backend/internal/housekeeping"
	"github.com/DanericNetwork/statusly/backend/internal/identity"
	"github.com/DanericNetwork/statusly/backend/internal/incident"
	"github.com/DanericNetwork/statusly/backend/internal/kuma"
	"github.com/DanericNetwork/statusly/backend/internal/localdial"
	"github.com/DanericNetwork/statusly/backend/internal/mail"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/move"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
	"github.com/DanericNetwork/statusly/backend/internal/push"
	"github.com/DanericNetwork/statusly/backend/internal/server"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/setup"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
	"github.com/DanericNetwork/statusly/backend/internal/store"
	"github.com/DanericNetwork/statusly/backend/internal/transfer"
	"github.com/DanericNetwork/statusly/backend/internal/updates"
)

// version is set at build time with -ldflags "-X main.version=${VERSION}".
var version = "dev"

// defaultAddr is where serve listens and where healthcheck looks.
const defaultAddr = ":8080"

const usage = `Usage: statusly <command>

Commands:
  serve        run the API
  migrate      apply the database migrations and exit
  check-db     check the schema and that APP_SECRET_KEY opens every secret
  export       write the whole instance to one encrypted file:
               statusly export --out <file> [--no-history]
  import       restore an export file into an empty database:
               statusly import <file>
  config       export or import the config file, readable JSON without secrets:
               statusly config export [--out <file>]
               statusly config import [--dry-run] <file>
  healthcheck  call the local /healthz and exit 0 or 1
  agent        run checks for a master on another server ("statusly agent help")
  version      print the version

Settings (environment):
  DATABASE_URL    Postgres URL without the password (serve, migrate, check-db, export, import, config)
  PGPASSWORD      Postgres password (serve, migrate, check-db, export, import, config)
  APP_SECRET_KEY  32 random bytes, base64, encrypts stored secrets (serve, check-db, export, import, config)
  STATUSLY_EXPORT_PASSPHRASE  passphrase for export and import, at least 12 characters (asked when unset)
  STATUSLY_TRANSFER_DIR       where an export uploaded in the setup wizard waits (serve, default the temp dir)
  STATUSLY_BUILTIN_AGENT_DIR  the built-in agent's state directory, shared with it, so serve makes and
                              enrolls it (serve; unset: no built-in agent)
  LISTEN_ADDR     address to listen on (default :8080)
  LOG_LEVEL       debug, info, warn or error (default info)
  SETUP_TOKEN     setup wizard token instead of the generated one (serve)

Every other setting is listed in .env.example.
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

	logger, level, err := newLogger(getenv("LOG_LEVEL"), stderr)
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
		err = serve(logger, level, addr, getenv)
	case "migrate":
		err = migrate(logger, getenv)
	case "check-db":
		err = checkDB(getenv, stdout)
	case "export":
		err = exportCommand(args[1:], logger, getenv, os.Stdin, stderr)
	case "import":
		err = importCommand(args[1:], logger, getenv, os.Stdin, stderr)
	case "config":
		err = configCommand(args[1:], logger, getenv, stdout)
	case "healthcheck":
		err = healthcheck(addr)
	case "agent":
		err = agentCommand(args[1:], logger, getenv, stdout)
	case "version":
		_, _ = fmt.Fprintln(stdout, version)
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if writeUsageError(err, args[0], stderr) {
		return 2
	}
	if err != nil {
		name := args[0]
		if name == "agent" && len(args) > 1 {
			name += " " + args[1]
		}
		logger.Error("command failed", "command", name, "error", err)
		return 1
	}
	return 0
}

// newLogger builds the JSON logger. Logs go to stderr so stdout stays free for
// command output such as "version". serve later moves the returned level to
// follow the log_level setting.
func newLogger(level string, w io.Writer) (*slog.Logger, *slog.LevelVar, error) {
	l := new(slog.LevelVar)
	if level != "" {
		if err := l.UnmarshalText([]byte(level)); err != nil {
			return nil, nil, fmt.Errorf("LOG_LEVEL %q: use debug, info, warn or error", level)
		}
	}
	logger := slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l}))
	slog.SetDefault(logger)
	return logger, l, nil
}

// serve applies pending migrations, loads the settings, then runs the API
// until SIGTERM or SIGINT. The migrations run under an advisory lock, so
// backends that start together apply each one once. It refuses to start
// without a usable APP_SECRET_KEY.
func serve(logger *slog.Logger, level *slog.LevelVar, addr string, getenv func(string) string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	box, err := crypt.FromEnv(getenv)
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool, logger); err != nil {
		return err
	}
	cfg, err := loadSettings(ctx, pool, box, level, getenv, logger)
	if err != nil {
		return err
	}
	go cfg.Watch(ctx)
	// moving freezes this server during a move to a new one: it refuses
	// writes and the agent API, and the background work below claims
	// nothing until the move is cancelled.
	moving, err := move.Load(ctx, pool, logger)
	if err != nil {
		return err
	}
	// A cancel wakes these workers, so they resume at once.
	moving.WakeOnCancel(mail.Channel, notification.WakeChannel, monitor.ChangedChannel)

	mailer := mail.New(pool, cfg, logger)
	a := auth.New(pool, auth.Config{
		SignupOpen: func() bool { return settings.Get(cfg, settings.SignupOpen) },
		SiteName:   func() string { return settings.Get(cfg, settings.SiteName) },
		Secure:     func() bool { return strings.HasPrefix(settings.Get(cfg, settings.PublicURL), "https://") },
		PublicURL:  func() string { return settings.Get(cfg, settings.PublicURL) },
		Mail:       mailer,
		Logger:     logger,
	})
	su, err := setup.Open(ctx, pool, box, getenv, setup.Config{
		Version:      version,
		Settings:     cfg,
		Auth:         a,
		Ready:        pool.Ping,
		UpToDate:     func(ctx context.Context) (bool, error) { return database.UpToDate(ctx, pool) },
		Integrations: []setup.Step{emailStep},
		Tests:        map[string]setup.Test{"email": emailTest(mailer)},
		Logger:       logger,
	})
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	// checks holds the monitor types: the ones agents check too (server
	// among them, which only agents check), push, which only the master
	// has (a push comes to the master's push URL), and docker, which only
	// agents check: the master only validates its configs, so it never
	// talks to a Docker.
	checks := checkTypes(getenv)
	checks.Register(pushcheck.Type, pushcheck.New())
	docker, err := dockercheck.New("")
	if err != nil {
		return err
	}
	checks.Register(dockercheck.Type, docker)
	monitors := monitor.New(pool, checks, box, func() string { return settings.Get(cfg, settings.PublicURL) }, logger)
	pushes := push.New(pool, cfg, logger)
	if err := pushes.EnsureKey(ctx); err != nil {
		return err
	}
	// ident is the instance identity: agents keep its public key and follow
	// a move only when it is signed with it.
	ident := identity.New(pool, cfg, logger)
	ident.SetLocalhostAlias(getenv(localdial.Env))
	if err := ident.EnsureKey(ctx); err != nil {
		return err
	}
	// notifiers holds the notification channel types. A channel of a type
	// that isn't registered here is refused with 422.
	notifiers := alertTypes()
	notifiers.Register(email.Type, email.New(mailer, func() string { return settings.Get(cfg, settings.TimeZone) }))
	notifiers.Register(webpush.Type, webpush.New(pushes, webpush.Options{
		Version:    version,
		PrivateKey: pushes.PrivateKey,
		Subject:    pushes.Subject,
		SiteName:   func() string { return settings.Get(cfg, settings.SiteName) },
		Logger:     logger,
	}))
	alerts := notification.New(pool, notifiers, box, notification.Config{
		SiteName:  func() string { return settings.Get(cfg, settings.SiteName) },
		Language:  func() string { return settings.Get(cfg, settings.DefaultLanguage) },
		PublicURL: func() string { return settings.Get(cfg, settings.PublicURL) },
		Logger:    logger,
	})
	transferSrc := transfer.Source{Box: box, Checks: checks, Notifiers: notifiers, Getenv: getenv, Version: version}
	transfers := transfer.New(pool, transferSrc, func() string { return settings.Get(cfg, settings.PublicURL) }, logger).
		UseSchedule(transfer.Schedule{Settings: cfg, Dir: getenv(transfer.ExportDirEnv)})
	restores := transfer.NewRestorer(ctx, pool, transferSrc, getenv(transfer.DirEnv), logger).
		UsePublicURL(func() string { return settings.Get(cfg, settings.PublicURL) })
	sender := transfer.NewSender(pool, transferSrc, moving, transfer.SenderConfig{
		PublicURL: func() string { return settings.Get(cfg, settings.PublicURL) },
		SiteName:  func() string { return settings.Get(cfg, settings.SiteName) },
		Logger:    logger,
	})
	hub := events.New(pool, logger)
	pages := statuspage.New(pool, box, logger).
		UseSecure(func() bool { return strings.HasPrefix(settings.Get(cfg, settings.PublicURL), "https://") })
	displays := display.New(pool, logger).UseLive(hub).UseServers(monitors).UseVersion(version)
	incidents := incident.New(pool, logger)
	windows := maintenance.New(pool, maintenance.Config{
		TimeZone: func() string { return settings.Get(cfg, settings.TimeZone) },
		Logger:   logger,
	})
	fileDeps := configdoc.Deps{Pool: pool, Monitors: monitors, Channels: alerts, Pages: pages, Windows: windows}
	configs := configdoc.New(fileDeps, logger)
	kumas := kuma.New(fileDeps, logger)
	registry := agents.New(pool, agents.Config{
		Identity:    ident,
		PublicURL:   func() string { return settings.Get(cfg, settings.PublicURL) },
		Monitors:    monitors,
		Maintenance: windows,
		LocalAlerts: agents.LocalAlertSources{
			Channels: alerts,
			Site: func() agentapi.Site {
				return agentapi.Site{
					Name:      settings.Get(cfg, settings.SiteName),
					Language:  settings.Get(cfg, settings.DefaultLanguage),
					PublicURL: settings.Get(cfg, settings.PublicURL),
					TimeZone:  settings.Get(cfg, settings.TimeZone),
				}
			},
			SMTP: func() agentapi.SMTP {
				return agentapi.SMTP{
					Host:     settings.Get(cfg, settings.SMTPHost),
					Port:     settings.Get(cfg, settings.SMTPPort),
					Username: settings.Get(cfg, settings.SMTPUsername),
					Password: settings.Get(cfg, settings.SMTPPassword),
					From:     settings.Get(cfg, settings.SMTPFrom),
					Security: settings.Get(cfg, settings.SMTPTLS),
				}
			},
			WebPush: func() agentapi.WebPush {
				return agentapi.WebPush{PrivateKey: pushes.PrivateKey(), Subject: pushes.Subject()}
			},
			PushSubscriptions: pushes.Subscriptions,
		},
		Builtin: agents.Builtin{Dir: getenv("STATUSLY_BUILTIN_AGENT_DIR"), Paused: moving.Moving},
		Logger:  logger,
	})

	updateCheck := updates.New(updates.Config{
		Version: version,
		Enabled: func() bool { return settings.Get(cfg, settings.UpdateCheck) },
		Agents:  store.New(pool).ListAgents,
		Logger:  logger,
	})

	// Background work stops with ctx; serve waits for it before closing
	// the pool.
	var background sync.WaitGroup
	defer background.Wait()
	hk := housekeeping.New(pool, logger,
		housekeeping.Job{Name: "prune_login_attempts", Every: time.Hour, Run: a.PruneLoginAttempts},
		housekeeping.Job{Name: "prune_auth_tokens", Every: time.Hour, Run: a.PruneAuthTokens},
		housekeeping.Job{Name: "build_rollups", Every: monitor.RollupEvery, Run: monitors.BuildRollups},
		housekeeping.Job{Name: "prune_check_results", Every: time.Hour, Run: func(ctx context.Context) error {
			return monitors.PruneResults(ctx, settings.Get(cfg, settings.RetentionRawDays))
		}},
		housekeeping.Job{Name: "prune_check_rollups", Every: time.Hour, Run: func(ctx context.Context) error {
			return monitors.PruneRollups(ctx, settings.Get(cfg, settings.RetentionRollupDays))
		}},
		housekeeping.Job{Name: "prune_notifications", Every: time.Hour, Run: func(ctx context.Context) error {
			return alerts.Prune(ctx, settings.Get(cfg, settings.RetentionRawDays))
		}},
		// Shorter than the runner's tick, so it runs on every tick: an
		// agent goes offline at most a minute after its third missed poll.
		housekeeping.Job{Name: "mark_agents_offline", Every: housekeeping.Tick / 2, Run: registry.MarkOffline},
		// Right after mark_agents_offline, so an agent that just went offline
		// has its host checked in the same tick.
		housekeeping.Job{Name: "probe_agent_hosts", Every: housekeeping.Tick / 2, Run: registry.ProbeHosts},
	)
	// Scheduled exports have a runner of their own: an export can take
	// minutes, and the jobs above must not wait for it. Every tick, so it
	// starts within a minute of export_time; RunSchedule works out whether
	// one is due.
	exportsHK := housekeeping.New(pool, logger,
		housekeeping.Job{Name: "scheduled_export", Every: housekeeping.Tick / 2, Run: transfers.RunSchedule},
	)
	// Once the admin announced the new URL, agents are told to follow it.
	moving.UseFollow(move.Follow{
		Check:     ident.Check,
		Agents:    registry.ServeMoved,
		PublicURL: func() string { return settings.Get(cfg, settings.PublicURL) },
	})
	background.Go(func() { moving.Run(ctx) })
	// Not paused in move mode: it ends the move of a failed transfer.
	background.Go(func() { sender.Run(ctx) })
	background.Go(func() { hk.PauseWhile(moving.Moving).Run(ctx) })
	background.Go(func() { exportsHK.PauseWhile(moving.Moving).Run(ctx) })
	background.Go(func() { mailer.Worker().PauseWhile(moving.Moving).Run(ctx) })
	background.Go(func() { alerts.Worker().PauseWhile(moving.Moving).Run(ctx) })
	background.Go(func() {
		monitors.Worker(func() int { return settings.Get(cfg, settings.CheckConcurrency) }).PauseWhile(moving.Moving).Run(ctx)
	})
	background.Go(func() { hub.Run(ctx) })
	// monitors_changed (woken on a cancel) wakes the windows too.
	background.Go(func() { windows.PauseWhile(moving.Moving).Run(ctx) })
	background.Go(func() { registry.Run(ctx) })
	background.Go(func() { registry.RunBuiltin(ctx) })

	srv := server.New(server.Config{
		Addr:    addr,
		Version: version,
		Logger:  logger,
		Ready:   pool.Ping,
		// The setup gate comes first: before setup nothing can move.
		Gate: func(h http.Handler) http.Handler { return su.Gate(moving.Gate(h)) },
	}, mergeRoutes(a.Routes(), a.AdminRoutes(), su.Routes(), su.AdminRoutes(), monitors.Routes(a), alerts.Routes(a), pushes.Routes(a),
		hub.Routes(a), pages.Routes(a), displays.Routes(a), incidents.Routes(a), windows.Routes(a), registry.AdminRoutes(a), registry.UserRoutes(a),
		registry.Routes(), transfers.AdminRoutes(a), restores.Routes(su.Wizard), moving.Routes(a),
		sender.AdminRoutes(a), sender.Routes(), ident.Routes(), configs.AdminRoutes(a), kumas.AdminRoutes(a), updateCheck.AdminRoutes(a)))
	err = srv.Run(ctx)
	stop() // if the server failed on its own, stop the background work too
	return err
}

// emailStep is the setup wizard's email step, and the Email tab of the
// admin settings. It is green once email is set up.
var emailStep = setup.Step{
	Name: "email",
	Settings: []string{
		settings.SMTPHost.Name(),
		settings.SMTPPort.Name(),
		settings.SMTPTLS.Name(),
		settings.SMTPUsername.Name(),
		settings.SMTPPassword.Name(),
		settings.SMTPFrom.Name(),
	},
	Tests: []string{"email"},
	Done:  mail.Configured,
}

// emailTest sends a test mail to the admin who pressed the button.
func emailTest(mailer *mail.Mailer) setup.Test {
	return func(ctx context.Context, admin auth.User) error {
		err := mailer.Test(ctx, admin.Email)
		if errors.Is(err, smtpmail.ErrNotConfigured) {
			return fmt.Errorf("%w: %w", setup.ErrCannotTest, err)
		}
		return err
	}
}

// loadSettings opens the settings and makes the log level follow log_level.
func loadSettings(ctx context.Context, pool *pgxpool.Pool, box *crypt.Box, level *slog.LevelVar,
	getenv func(string) string, logger *slog.Logger,
) (*settings.Store, error) {
	cfg, err := settings.Open(ctx, pool, box, getenv, logger)
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	follow := func() {
		// The catalog only allows valid names, so this can't fail.
		_ = level.UnmarshalText([]byte(settings.Get(cfg, settings.LogLevel)))
	}
	follow()
	cfg.OnChange(follow)
	return cfg, nil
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
