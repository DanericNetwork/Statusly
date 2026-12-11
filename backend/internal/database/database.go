// Package database opens the Postgres pool and applies the migrations.
// Postgres is the only data store: there is no Redis.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	neturl "net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/DanericNetwork/statusly/backend/migrations"
)

// MaxConns is the pool size. It is set explicitly, so the pgx default (the
// number of CPUs, at least 4) never decides how many connections we hold.
const MaxConns = 20

// Open creates the connection pool from DATABASE_URL and PGPASSWORD.
// DATABASE_URL holds everything but the password, so it can be logged and
// shown; the password comes from PGPASSWORD only. Open does not connect:
// the first query, Ping or Migrate does.
func Open(ctx context.Context, getenv func(string) string) (*pgxpool.Pool, error) {
	url := getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	if hasPassword(url) {
		return nil, errors.New("DATABASE_URL contains a password: put it in PGPASSWORD instead")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL: %w", err)
	}
	cfg.ConnConfig.Password = getenv("PGPASSWORD")
	cfg.MaxConns = MaxConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	return pool, nil
}

// keywordPassword finds a password in a keyword/value connection string
// such as "host=db user=statusly password=secret".
var keywordPassword = regexp.MustCompile(`(^|\s)password\s*=`)

// hasPassword reports whether a connection string holds a password, in URL
// form (postgres://user:secret@host/db) or keyword/value form. It looks at
// the string itself: pgx would also pick up PGPASSWORD from the environment.
func hasPassword(conn string) bool {
	if strings.HasPrefix(conn, "postgres://") || strings.HasPrefix(conn, "postgresql://") {
		u, err := neturl.Parse(conn)
		if err != nil {
			return false // ParseConfig reports the error
		}
		_, set := u.User.Password()
		return set || u.Query().Has("password")
	}
	return keywordPassword.MatchString(conn)
}

// lockRetry and lockRetries set how a second process waits for the migration
// lock: it tries again every second, for up to 5 minutes.
const (
	lockRetry   = 1 // seconds
	lockRetries = 300
)

// Migrate applies every pending migration. It holds a Postgres advisory lock
// while it runs, so two processes that start at the same time never apply a
// migration twice: the second one waits and then finds nothing to do.
func Migrate(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	db := stdlib.OpenDBFromPool(pool)
	// Closing this *sql.DB leaves the pool open.
	defer func() { _ = db.Close() }()

	provider, err := newProvider(db)
	if err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	for _, r := range results {
		logger.InfoContext(ctx, "migration applied",
			"version", r.Source.Version,
			"file", r.Source.Path,
			"duration_ms", r.Duration.Milliseconds())
	}
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	if len(results) == 0 {
		logger.InfoContext(ctx, "database is up to date")
	}
	return nil
}

// UpToDate reports whether every migration has been applied. It doesn't
// take the migration lock, so it never waits for a running Migrate.
func UpToDate(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := newProvider(db)
	if err != nil {
		return false, err
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return false, fmt.Errorf("check migrations: %w", err)
	}
	return !pending, nil
}

func newProvider(db *sql.DB) (*goose.Provider, error) {
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(lockRetry, lockRetries))
	if err != nil {
		return nil, fmt.Errorf("migration lock: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	return provider, nil
}
