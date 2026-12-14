package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/mail"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
	"github.com/DanericNetwork/statusly/backend/internal/push"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

const configUsage = `Usage:
  statusly config export [--out <file>]
      write the config file (monitors, status pages, channels and
      maintenance windows, without secrets) to <file>, or to stdout
  statusly config import [--dry-run] [--json] <file>
      import a config file; with --dry-run, only show what it would do
`

// configCommand exports or imports the config file (internal/configdoc).
// Both are safe while serve runs: an export reads one snapshot, and an
// import writes in one transaction, like the editors do.
func configCommand(args []string, logger *slog.Logger, getenv func(string) string, stdout io.Writer) error {
	var cmd string
	var rest []string
	if len(args) > 0 {
		cmd, rest = args[0], args[1:]
	}
	if cmd == "" {
		return &usageError{msg: "config: name export or import\n\n" + configUsage}
	}
	switch cmd {
	case "export":
		return configExport(rest, getenv, stdout)
	case "import":
		return configImport(rest, logger, getenv, stdout)
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, configUsage)
		return nil
	}
	return &usageError{msg: fmt.Sprintf("config: unknown command %q\n\n%s", cmd, configUsage)}
}

// configDeps opens the database and the services an import writes
// through. close closes the pool.
func configDeps(ctx context.Context, getenv func(string) string, logger *slog.Logger) (d configdoc.Deps, closeDB func(), err error) {
	box, err := crypt.FromEnv(getenv)
	if err != nil {
		return d, nil, err
	}
	checks, err := allCheckTypes(getenv)
	if err != nil {
		return d, nil, err
	}
	pool, err := database.Open(ctx, getenv)
	if err != nil {
		return d, nil, err
	}
	cfg, err := loadSettings(ctx, pool, box, new(slog.LevelVar), getenv, logger)
	if err != nil {
		pool.Close()
		return d, nil, err
	}
	publicURL := func() string { return settings.Get(cfg, settings.PublicURL) }
	// The channel types as serve has them, so an import finds the same
	// types available: email once SMTP is set up, web push with its key.
	pushes := push.New(pool, cfg, logger)
	notifiers := alertTypes()
	notifiers.Register(email.Type, email.New(mail.New(pool, cfg, logger), func() string { return settings.Get(cfg, settings.TimeZone) }))
	notifiers.Register(webpush.Type, webpush.New(pushes, webpush.Options{
		Version:    version,
		PrivateKey: pushes.PrivateKey,
		Subject:    pushes.Subject,
		SiteName:   func() string { return settings.Get(cfg, settings.SiteName) },
		Logger:     logger,
	}))
	d = configdoc.Deps{
		Pool:     pool,
		Monitors: monitor.New(pool, checks, box, publicURL, logger),
		Channels: notification.New(pool, notifiers, box, notification.Config{
			SiteName:  func() string { return settings.Get(cfg, settings.SiteName) },
			Language:  func() string { return settings.Get(cfg, settings.DefaultLanguage) },
			PublicURL: publicURL,
			Logger:    logger,
		}),
		Pages: statuspage.New(pool, box, logger),
		Windows: maintenance.New(pool, maintenance.Config{
			TimeZone: func() string { return settings.Get(cfg, settings.TimeZone) },
			Logger:   logger,
		}),
	}
	return d, pool.Close, nil
}

func configExport(args []string, getenv func(string) string, stdout io.Writer) error {
	out := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "--out" || a == "-out") && i+1 < len(args):
			out = args[i+1]
			i++
		default:
			return &usageError{msg: fmt.Sprintf("config export: unexpected argument %q\n\n%s", a, configUsage)}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// An export logs nothing worth seeing on stdout, which may be the file.
	d, closeDB, err := configDeps(ctx, getenv, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	defer closeDB()
	doc, err := configdoc.Export(ctx, d)
	if err != nil {
		return err
	}
	raw, err := configdoc.Encode(doc)
	if err != nil {
		return err
	}
	if out == "" {
		_, err = stdout.Write(raw)
		return err
	}
	return os.WriteFile(out, raw, 0o600) //nolint:gosec // the admin names the file to write
}

func configImport(args []string, logger *slog.Logger, getenv func(string) string, stdout io.Writer) error {
	dryRun, asJSON, name := false, false, ""
	for _, a := range args {
		switch a {
		case "--dry-run", "-dry-run":
			dryRun = true
		case "--json", "-json":
			asJSON = true
		default:
			if name != "" || a == "" || a[0] == '-' {
				return &usageError{msg: fmt.Sprintf("config import: unexpected argument %q\n\n%s", a, configUsage)}
			}
			name = a
		}
	}
	if name == "" {
		return &usageError{msg: "config import: name the file\n\n" + configUsage}
	}
	raw, err := os.ReadFile(name) //nolint:gosec // the admin names the file to read
	if err != nil {
		return err
	}
	if len(raw) > configdoc.MaxSize {
		return fmt.Errorf("%s: larger than %d bytes", name, configdoc.MaxSize)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	report, err := func() (configdoc.Report, error) {
		doc, err := configdoc.Parse(raw)
		if err != nil {
			return configdoc.Report{}, err
		}
		d, closeDB, err := configDeps(ctx, getenv, logger)
		if err != nil {
			return configdoc.Report{}, err
		}
		defer closeDB()
		return configdoc.Import(ctx, d, doc, !dryRun)
	}()
	if invalid, ok := errors.AsType[*configdoc.InvalidError](err); ok {
		if asJSON {
			_ = writeIndented(stdout, map[string]any{"error": "The file has problems.", "fields": invalid.Fields, "warnings": invalid.Warnings})
		} else {
			_, _ = fmt.Fprintf(stdout, "%s has problems; nothing was imported:\n", name)
			for _, path := range slices.Sorted(maps.Keys(invalid.Fields)) {
				_, _ = fmt.Fprintf(stdout, "  %s: %s\n", path, invalid.Fields[path])
			}
			if len(invalid.Warnings) > 0 {
				_, _ = fmt.Fprintln(stdout, "\nLeft out, which may explain them:")
				for _, w := range invalid.Warnings {
					_, _ = fmt.Fprintf(stdout, "  %s: %s\n", w.At, w.Message)
				}
			}
		}
		return fmt.Errorf("%s: %d problems", name, len(invalid.Fields))
	}
	if err != nil {
		return err
	}
	if asJSON {
		return writeIndented(stdout, report)
	}
	printReport(stdout, report)
	return nil
}

func writeIndented(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// printReport writes what an import did, or would do, for a person.
func printReport(w io.Writer, r configdoc.Report) {
	verb := map[string]string{
		configdoc.ActionCreate: "create", configdoc.ActionUpdate: "update",
		configdoc.ActionUnchanged: "unchanged", configdoc.ActionSkip: "skip",
	}
	for _, it := range r.Items {
		_, _ = fmt.Fprintf(w, "%-9s  %-18s  %s (%s)\n", verb[it.Action], it.Kind, it.Name, it.Ref)
	}
	if len(r.Secrets) > 0 {
		_, _ = fmt.Fprintln(w, "\nSecrets that still need a value:")
		for _, s := range r.Secrets {
			_, _ = fmt.Fprintf(w, "  %s %s: %s  (%s)\n", s.Kind, s.Ref, s.Path, s.At)
		}
	}
	if len(r.Warnings) > 0 {
		_, _ = fmt.Fprintln(w, "\nLeft out:")
		for _, wn := range r.Warnings {
			_, _ = fmt.Fprintf(w, "  %s: %s\n", wn.At, wn.Message)
		}
	}
	format := "\nImported: %d created, %d updated, %d unchanged, %d skipped.\n"
	if !r.Applied {
		format = "\nDry run, nothing changed: %d to create, %d to update, %d unchanged, %d to skip.\n"
	}
	_, _ = fmt.Fprintf(w, format, r.Counts[configdoc.ActionCreate], r.Counts[configdoc.ActionUpdate],
		r.Counts[configdoc.ActionUnchanged], r.Counts[configdoc.ActionSkip])
}
