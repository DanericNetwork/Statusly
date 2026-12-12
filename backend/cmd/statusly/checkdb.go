package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbcheck"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
)

// checkDB checks that the database has every migration and that
// APP_SECRET_KEY opens every stored secret, and prints what it found. It
// changes nothing, so it is safe on the live database. The restore drill
// runs it against a restored dump.
func checkDB(getenv func(string) string, stdout io.Writer) error {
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

	checks, err := allCheckTypes(getenv)
	if err != nil {
		return err
	}
	report, err := dbcheck.Run(ctx, pool, dbcheck.Options{
		Box:       box,
		Checks:    checks,
		Notifiers: allAlertTypes(),
	})
	if err != nil {
		return err
	}
	if err := report.Write(stdout); err != nil {
		return err
	}
	if n := report.Failed(); n > 0 {
		return fmt.Errorf("%d of %d checks failed", n, len(report))
	}
	return nil
}

// allCheckTypes and allAlertTypes hold the same types as serve, so every
// type's secret settings are known. They are only asked for those: the
// email and webpush notifiers get nothing to send with.
func allCheckTypes(getenv func(string) string) (*check.Registry, error) {
	checks := checkTypes(getenv)
	checks.Register(pushcheck.Type, pushcheck.New())
	docker, err := dockercheck.New("")
	if err != nil {
		return nil, err
	}
	checks.Register(dockercheck.Type, docker)
	return checks, nil
}

func allAlertTypes() *notify.Registry {
	notifiers := alertTypes()
	notifiers.Register(email.Type, email.New(nil, nil))
	notifiers.Register(webpush.Type, webpush.New(nil, webpush.Options{}))
	return notifiers
}
