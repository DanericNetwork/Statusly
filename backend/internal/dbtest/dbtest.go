// Package dbtest gives each test its own Postgres database.
//
// Set TEST_DATABASE_URL to a server where the user may create databases, for
// example postgres://postgres@localhost:5432/postgres?sslmode=disable. The
// password, if any, can sit in the URL or in PGPASSWORD. Without
// TEST_DATABASE_URL the tests that need a database are skipped.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/database"
)

// cleanupTimeout bounds the DROP DATABASE when a test ends.
const cleanupTimeout = 30 * time.Second

// EmptyDB creates a database with a random name, applies every migration
// and returns a pool for it. The database is dropped when the test ends.
// The test is skipped when TEST_DATABASE_URL is unset.
func EmptyDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool := UnmigratedDB(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := database.Migrate(t.Context(), pool, logger); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}
	return pool
}

// UnmigratedDB is EmptyDB without the migrations: the database has no
// tables at all. Tests of the migrations themselves use it.
func UnmigratedDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := t.Context()

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("dbtest: connect to TEST_DATABASE_URL: %v", err)
	}
	defer func() { _ = admin.Close(context.WithoutCancel(ctx)) }()

	name := "statusly_test_" + randomSuffix(t)
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("dbtest: create database: %v", err)
	}
	t.Cleanup(func() { dropDatabase(t, adminURL, ident) })

	cfg, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("dbtest: TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.Database = name
	cfg.MaxConns = database.MaxConns
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("dbtest: create pool: %v", err)
	}
	// Cleanups run last in, first out: the pool closes before the drop.
	t.Cleanup(pool.Close)
	return pool
}

func dropDatabase(t testing.TB, adminURL, ident string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Errorf("dbtest: connect to drop %s: %v", ident, err)
		return
	}
	defer func() { _ = admin.Close(ctx) }()
	// FORCE ends connections the test left open, such as a held advisory lock.
	if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
		t.Errorf("dbtest: drop %s: %v", ident, err)
	}
}

func randomSuffix(t testing.TB) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("dbtest: random name: %v", err)
	}
	return hex.EncodeToString(b)
}
