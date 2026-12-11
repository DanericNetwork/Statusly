package store_test

import (
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

func TestHousekeepingRuns(t *testing.T) {
	q := store.New(dbtest.EmptyDB(t))
	ctx := t.Context()
	started := time.Now().UTC().Truncate(time.Microsecond)

	if err := q.StartHousekeepingRun(ctx, store.StartHousekeepingRunParams{Job: "prune", StartedAt: started}); err != nil {
		t.Fatal(err)
	}
	run, err := q.GetHousekeepingRun(ctx, "prune")
	if err != nil {
		t.Fatal(err)
	}
	if !run.StartedAt.Equal(started) || run.FinishedAt != nil || run.Error != nil {
		t.Errorf("after start: %+v", run)
	}

	finished := started.Add(time.Second)
	msg := "disk full"
	if err := q.FinishHousekeepingRun(ctx, store.FinishHousekeepingRunParams{Job: "prune", FinishedAt: &finished, Error: &msg}); err != nil {
		t.Fatal(err)
	}
	run, err = q.GetHousekeepingRun(ctx, "prune")
	if err != nil {
		t.Fatal(err)
	}
	if run.FinishedAt == nil || !run.FinishedAt.Equal(finished) || run.Error == nil || *run.Error != msg {
		t.Errorf("after finish: %+v", run)
	}

	// A new start clears the last outcome.
	if err := q.StartHousekeepingRun(ctx, store.StartHousekeepingRunParams{Job: "prune", StartedAt: finished}); err != nil {
		t.Fatal(err)
	}
	run, err = q.GetHousekeepingRun(ctx, "prune")
	if err != nil {
		t.Fatal(err)
	}
	if run.FinishedAt != nil || run.Error != nil {
		t.Errorf("after restart: %+v", run)
	}
}
