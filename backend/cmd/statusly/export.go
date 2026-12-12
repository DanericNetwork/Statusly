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
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/transfer"
)

// passphraseEnv holds the export passphrase, for scripts.
const passphraseEnv = "STATUSLY_EXPORT_PASSPHRASE" //nolint:gosec // the variable's name, not a credential

// exportCommand writes the whole instance to one encrypted file. It reads
// one snapshot and changes nothing, so it is safe while serve runs. The
// file appears only once it is complete: until then it is <file>.partial.
func exportCommand(args []string, logger *slog.Logger, getenv func(string) string, stdin io.Reader, stderr io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("out", "", "the file to write")
	noHistory := fs.Bool("no-history", false, "leave out check results, rollups, metrics and the notification log")
	if err := fs.Parse(args); err != nil {
		return &usageError{msg: "export: " + err.Error()}
	}
	if fs.NArg() > 0 {
		return &usageError{msg: fmt.Sprintf("export: unexpected argument %q", fs.Arg(0))}
	}
	if *out == "" {
		return &usageError{msg: "export: name the file with --out"}
	}

	box, err := crypt.FromEnv(getenv)
	if err != nil {
		return err
	}
	passphrase, err := exportPassphrase(getenv, stdin, stderr)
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

	partial := *out + ".partial"
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // the admin names the file to write
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = os.Remove(partial)
		}
	}()

	start := time.Now()
	m, err := transfer.Export(ctx, pool, transfer.Source{
		Box: box, Checks: checks, Notifiers: allAlertTypes(), Getenv: getenv, Version: version,
	}, transfer.ExportOptions{Passphrase: passphrase, History: !*noHistory}, f)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(partial, *out); err != nil {
		return err
	}
	done = true

	var rows int64
	for _, t := range m.Tables {
		rows += t.Rows
	}
	size := int64(0)
	if fi, err := os.Stat(*out); err == nil {
		size = fi.Size()
	}
	logger.Info("export written", "file", filepath.Clean(*out), "bytes", size, "tables", len(m.Tables),
		"rows", rows, "history", m.History, "final", m.Final, "duration", time.Since(start).Round(time.Millisecond))
	return nil
}

// exportPassphrase takes the passphrase from STATUSLY_EXPORT_PASSPHRASE,
// else asks for it twice on the terminal.
func exportPassphrase(getenv func(string) string, stdin io.Reader, stderr io.Writer) (string, error) {
	if p := getenv(passphraseEnv); p != "" {
		if len([]rune(p)) < transfer.MinPassphrase {
			return "", fmt.Errorf("%s: %w", passphraseEnv, transfer.ErrPassphrase)
		}
		return p, nil
	}
	f, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", fmt.Errorf("set %s, or run export in a terminal to type the passphrase", passphraseEnv)
	}
	ask := func(prompt string) (string, error) {
		_, _ = fmt.Fprint(stderr, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(stderr)
		return string(b), err
	}
	p, err := ask("Passphrase for the export: ")
	if err != nil {
		return "", err
	}
	if len([]rune(p)) < transfer.MinPassphrase {
		return "", transfer.ErrPassphrase
	}
	again, err := ask("The same passphrase again: ")
	if err != nil {
		return "", err
	}
	if again != p {
		return "", errors.New("the passphrases differ")
	}
	return p, nil
}
