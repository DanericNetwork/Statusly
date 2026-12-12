package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/transfer"
)

// importCommand restores an export file into this server's empty database:
// a fresh install, or a database serve never ran on. It checks the whole
// file before it writes anything, and leaves the database empty again when
// it fails, so it can be retried.
func importCommand(args []string, logger *slog.Logger, getenv func(string) string, stdin io.Reader, stderr io.Writer) error {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		return &usageError{msg: "import: name the export file: statusly import <file>"}
	}
	name := args[0]

	box, err := crypt.FromEnv(getenv)
	if err != nil {
		return err
	}
	passphrase, err := importPassphrase(getenv, stdin, stderr)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	pool, err := database.Open(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	checks, err := allCheckTypes(getenv)
	if err != nil {
		return err
	}
	src := transfer.Source{Box: box, Checks: checks, Notifiers: allAlertTypes(), Getenv: getenv, Version: version}

	// Refused before the file is read, which takes a while for a big one.
	if has, err := transfer.HasData(ctx, pool); err != nil {
		return err
	} else if has {
		return transfer.ErrNotEmpty
	}

	start := time.Now()
	f, err := os.Open(name) //nolint:gosec // the admin names the file to read
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	c, err := transfer.Verify(f, passphrase)
	if err != nil {
		return err
	}
	m := c.Manifest
	logger.Info("export checked", "source", m.PublicURL, "created_at", m.CreatedAt, "app_version", m.AppVersion,
		"history", m.History, "tables", len(m.Tables), "rows", c.Rows(), "bytes", c.Size)

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	var last transfer.Step
	err = transfer.Restore(ctx, pool, src, c, f, transfer.RestoreOptions{
		Passphrase: passphrase,
		Logger:     logger,
		Progress: func(p transfer.Progress) {
			if p.Step != last {
				last = p.Step
				logger.Info("restore step", "step", p.Step)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("restore: %w (the database is empty again)", err)
	}
	logger.Info("restore finished: start serve and sign in with an account of the old server",
		"duration", time.Since(start).Round(time.Millisecond))
	return nil
}

// importPassphrase takes the passphrase from STATUSLY_EXPORT_PASSPHRASE,
// else asks for it once on the terminal: a wrong one fails at once.
func importPassphrase(getenv func(string) string, stdin io.Reader, stderr io.Writer) (string, error) {
	if p := getenv(passphraseEnv); p != "" {
		return p, nil
	}
	f, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", fmt.Errorf("set %s, or run import in a terminal to type the passphrase", passphraseEnv)
	}
	_, _ = fmt.Fprint(stderr, "Passphrase of the export: ")
	b, err := term.ReadPassword(int(f.Fd()))
	_, _ = fmt.Fprintln(stderr)
	return string(b), err
}
