package database_test

import (
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/migrations"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestOpen(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{"unset", "", "DATABASE_URL is not set"},
		{"password in URL", "postgres://statusly:secret@db:5432/statusly", "contains a password"},
		{"password in query", "postgres://statusly@db:5432/statusly?password=secret", "contains a password"},
		{"password keyword", "host=db user=statusly password=secret", "contains a password"},
		{"bad URL", "postgres://db:notaport/statusly", "DATABASE_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := database.Open(t.Context(), env(map[string]string{"DATABASE_URL": tt.url}))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error leaks the password: %v", err)
			}
		})
	}

	t.Run("password and pool size", func(t *testing.T) {
		pool, err := database.Open(t.Context(), env(map[string]string{
			"DATABASE_URL": "postgres://statusly@db:5432/statusly",
			"PGPASSWORD":   "secret",
		}))
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		cfg := pool.Config()
		if cfg.ConnConfig.Password != "secret" {
			t.Errorf("password not taken from PGPASSWORD")
		}
		if cfg.MaxConns != database.MaxConns {
			t.Errorf("MaxConns = %d, want %d", cfg.MaxConns, database.MaxConns)
		}
	})
}

func TestEveryMigrationHasUpAndDown(t *testing.T) {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations embedded: %v", err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(migrations.FS, f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "-- +goose Up") || !strings.Contains(string(b), "-- +goose Down") {
			t.Errorf("%s needs a -- +goose Up and a -- +goose Down section", f)
		}
	}
}

// TestMigrateConcurrently starts several migrations on one empty database at
// once, each with its own pool, as backends starting together would. Without
// the lock, the losers would fail on CREATE TABLE of a table that exists.
func TestMigrateConcurrently(t *testing.T) {
	first := dbtest.UnmigratedDB(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	const n = 4
	pools := []*pgxpool.Pool{first}
	for range n - 1 {
		p, err := pgxpool.NewWithConfig(t.Context(), first.Config())
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		pools = append(pools, p)
	}

	var wg sync.WaitGroup
	errs := make([]error, n)
	for i, p := range pools {
		wg.Go(func() { errs[i] = database.Migrate(t.Context(), p, logger) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("migrate %d: %v", i, err)
		}
	}

	files, _ := fs.Glob(migrations.FS, "*.sql")
	var applied int
	err := first.QueryRow(t.Context(),
		"SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&applied)
	if err != nil {
		t.Fatal(err)
	}
	if applied != len(files) {
		t.Errorf("%d migrations recorded, want %d (each applied once)", applied, len(files))
	}

	// Running again finds nothing to do.
	if err := database.Migrate(t.Context(), first, logger); err != nil {
		t.Errorf("second migrate: %v", err)
	}
}

// TestMigrateTo goes down to an older schema and back up, as a restore of
// an older export does.
func TestMigrateTo(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	logger := slog.New(slog.DiscardHandler)
	versions, err := database.Versions()
	if err != nil {
		t.Fatal(err)
	}
	newest, older := versions[len(versions)-1], versions[len(versions)-2]
	schemaAt := func(want int64) {
		t.Helper()
		s, err := database.ReadSchema(t.Context(), pool)
		if err != nil || s.Current != want {
			t.Fatalf("schema = %d, %v; want %d", s.Current, err, want)
		}
	}
	if err := database.MigrateTo(t.Context(), pool, logger, older); err != nil {
		t.Fatalf("down: %v", err)
	}
	schemaAt(older)
	if err := database.MigrateTo(t.Context(), pool, logger, newest); err != nil {
		t.Fatalf("up: %v", err)
	}
	schemaAt(newest)
	if err := database.MigrateTo(t.Context(), pool, logger, newest+1); err == nil {
		t.Fatal("MigrateTo a version this binary doesn't have passed")
	}
}
