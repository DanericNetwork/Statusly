package transfer

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/identity"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

func identityOn(t *testing.T, pool *pgxpool.Pool, box *crypt.Box) *identity.Service {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, err := settings.Open(t.Context(), pool, box, func(string) string { return "" }, discard)
	if err != nil {
		t.Fatal(err)
	}
	s := identity.New(pool, cfg, discard)
	if err := s.EnsureKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// A restored server is the same instance, with the same key, so agents
// follow a move to it: the old master's check of it passes.
func TestRestoredServerIsTheSameInstance(t *testing.T) {
	srcPool := dbtest.EmptyDB(t)
	srcBox := newBox(t)
	seed(t, srcPool, srcBox)
	old := identityOn(t, srcPool, srcBox)
	file := export(t, srcPool, source(srcBox, nil), false)

	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)
	identityOn(t, pool, box) // its own key and id, from its first start
	if err := restore(t, pool, box, file, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	restored := identityOn(t, pool, box)

	want, err := old.Identity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got, err := restored.Identity(t.Context())
	if err != nil || got != want {
		t.Fatalf("restored identity %+v (%v), want %+v", got, err, want)
	}
	mux := http.NewServeMux()
	for pattern, h := range restored.Routes() {
		mux.Handle(pattern, h)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	if err := old.Check(t.Context(), srv.URL); err != nil {
		t.Errorf("the old master's check of the restored server: %v", err)
	}
}
