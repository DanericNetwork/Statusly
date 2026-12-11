package dbtest_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

func TestEmptyDB(t *testing.T) {
	var name string
	t.Run("creates and migrates", func(t *testing.T) {
		pool := dbtest.EmptyDB(t)
		if err := pool.QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
			t.Fatal(err)
		}
		var rows int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM housekeeping_runs").Scan(&rows); err != nil {
			t.Fatalf("migrations not applied: %v", err)
		}
		if rows != 0 {
			t.Errorf("housekeeping_runs has %d rows, want 0", rows)
		}
	})
	if name == "" {
		return // skipped
	}

	// The subtest's cleanup has run: its database is gone.
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Errorf("database %s still exists after the test", name)
	}
}
