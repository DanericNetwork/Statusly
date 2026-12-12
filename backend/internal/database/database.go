// Package database opens the Postgres pool and applies the migrations.
// Postgres is the only data store: there is no Redis.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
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

// MigrateTo brings the database to one migration version, up or down. A
// restore uses it: an export loads into the schema it was taken from, and
// Migrate then brings the data up to date. Down runs each migration's Down
// section, so only use it on a database without data.
func MigrateTo(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, version int64) error {
	known, err := migrationVersions()
	if err != nil {
		return err
	}
	if !slices.Contains(known, version) {
		return fmt.Errorf("this binary has no migration %d", version)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := newProvider(db)
	if err != nil {
		return err
	}
	current, err := provider.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	var results []*goose.MigrationResult
	switch {
	case current < version:
		results, err = provider.UpTo(ctx, version)
	case current > version:
		results, err = provider.DownTo(ctx, version)
	}
	for _, r := range results {
		logger.InfoContext(ctx, "migration applied",
			"version", r.Source.Version,
			"direction", r.Direction,
			"duration_ms", r.Duration.Milliseconds())
	}
	if err != nil {
		return fmt.Errorf("migrate to %d: %w", version, err)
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

// Schema is how far a database's migrations are, next to the ones in this
// binary.
type Schema struct {
	// Current is the newest migration applied to the database, 0 for none.
	Current int64
	// Newest is the newest migration in this binary.
	Newest int64
	// Missing lists the binary's migrations the database doesn't have,
	// older ones included.
	Missing []int64
}

// UpToDate reports whether the database has every migration of this binary
// and none from a newer one.
func (s Schema) UpToDate() bool {
	return len(s.Missing) == 0 && s.Current == s.Newest
}

// Querier runs a query: a pool, a connection or a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ReadSchema reads goose's version table. Unlike Migrate and UpToDate it
// never writes, not even goose's table when it is missing, so it is safe on
// a read-only transaction.
func ReadSchema(ctx context.Context, q Querier) (Schema, error) {
	known, err := migrationVersions()
	if err != nil {
		return Schema{}, err
	}
	s := Schema{Newest: known[len(known)-1]}

	var exists bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('goose_db_version') IS NOT NULL`).Scan(&exists); err != nil {
		return Schema{}, fmt.Errorf("read the schema version: %w", err)
	}
	if !exists {
		s.Missing = known
		return s, nil
	}
	rows, err := q.Query(ctx, `
		SELECT DISTINCT version_id FROM goose_db_version WHERE version_id > 0 AND is_applied`)
	if err != nil {
		return Schema{}, fmt.Errorf("read the schema version: %w", err)
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return Schema{}, fmt.Errorf("read the schema version: %w", err)
	}
	have := make(map[int64]bool, len(applied))
	for _, v := range applied {
		have[v] = true
		s.Current = max(s.Current, v)
	}
	for _, v := range known {
		if !have[v] {
			s.Missing = append(s.Missing, v)
		}
	}
	return s, nil
}

// migrationVersions returns the versions of the embedded migrations, in
// ascending order.
func migrationVersions() ([]int64, error) {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, err
	}
	versions := make([]int64, 0, len(files))
	for _, f := range files {
		v, err := goose.NumericComponent(f)
		if err != nil {
			return nil, fmt.Errorf("migration %s: %w", f, err)
		}
		versions = append(versions, v)
	}
	if len(versions) == 0 {
		return nil, errors.New("no migrations embedded")
	}
	slices.Sort(versions)
	return versions, nil
}

// Versions returns the versions of the migrations in this binary, in
// ascending order.
func Versions() ([]int64, error) { return migrationVersions() }
