package monitor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/housekeeping"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Rollup periods: the buckets of check_rollups and server_metric_rollups,
// in UTC.
const (
	PeriodHour = "hour"
	PeriodDay  = "day"
)

const (
	// RollupEvery is how often the build_rollups job runs. The stats read
	// the rollups, so they trail the checks by up to this much.
	RollupEvery = 5 * time.Minute
	// day is a UTC day: time.Truncate counts from midnight UTC.
	day = 24 * time.Hour
	// pruneBatch is how many results one delete statement removes.
	pruneBatch = 10_000
)

// rollupSlack is how far, beyond the longest timeout, a build looks back
// for results recorded since the previous build: the time it takes to
// record a result, the time between builds (the runner starts a due job up
// to a tick late) and a minute to spare.
const rollupSlack = recordTimeout + RollupEvery + housekeeping.Tick + time.Minute

// rollupSince returns the start of the oldest results the next build reads
// again, or false when there are no results. A result is written up to
// its monitor's timeout after its checked_at, so the buckets that a late
// result can still land in are rebuilt on every run, as is everything after
// the newest hourly bucket, should the builds have stopped for a while.
// Without any rollups yet, the build reads every result.
func rollupSince(ctx context.Context, q *store.Queries, now time.Time) (time.Time, bool, error) {
	oldest, err := q.OldestCheckResult(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("oldest result: %w", err)
	}
	newest, err := q.NewestHourlyRollup(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return oldest, true, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("newest rollup: %w", err)
	}
	timeout, err := q.MaxMonitorTimeout(ctx)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("longest timeout: %w", err)
	}
	since := now.Add(-time.Duration(timeout)*time.Second - rollupSlack)
	if newest.Before(since) {
		since = newest
	}
	return since, true, nil
}

// BuildRollups rebuilds the hourly and daily rollups that new results may
// have changed, the current hour and day included, and those of results an
// agent delivered late (check_rollup_backfill), with the response times
// per location and the server metric rollups of the same buckets. A server sample is stored in the
// transaction of its check result, so whatever covers the results covers
// the samples too. The build_rollups housekeeping job runs it.
func (s *Service) BuildRollups(ctx context.Context) error {
	now := s.now()
	return s.inTx(ctx, func(q *store.Queries) error {
		since, ok, err := rollupSince(ctx, q, now)
		if err != nil || !ok {
			return err
		}
		backfills, err := q.TakeRollupBackfill(ctx)
		if err != nil {
			return fmt.Errorf("take backfills: %w", err)
		}
		for _, b := range backfills {
			if b.Before(since) {
				since = b
			}
		}
		hours, err := q.BuildCheckRollups(ctx, store.BuildCheckRollupsParams{Period: PeriodHour, Since: since.Truncate(time.Hour)})
		if err != nil {
			return fmt.Errorf("build hourly rollups: %w", err)
		}
		days, err := q.BuildCheckRollups(ctx, store.BuildCheckRollupsParams{Period: PeriodDay, Since: since.Truncate(day)})
		if err != nil {
			return fmt.Errorf("build daily rollups: %w", err)
		}
		_, err = q.BuildCheckLocationRollups(ctx, store.BuildCheckLocationRollupsParams{Period: PeriodHour, Since: since.Truncate(time.Hour)})
		if err != nil {
			return fmt.Errorf("build hourly location rollups: %w", err)
		}
		_, err = q.BuildCheckLocationRollups(ctx, store.BuildCheckLocationRollupsParams{Period: PeriodDay, Since: since.Truncate(day)})
		if err != nil {
			return fmt.Errorf("build daily location rollups: %w", err)
		}
		serverHours, err := q.BuildServerMetricRollups(ctx, store.BuildServerMetricRollupsParams{Period: PeriodHour, Since: since.Truncate(time.Hour)})
		if err != nil {
			return fmt.Errorf("build hourly server metric rollups: %w", err)
		}
		serverDays, err := q.BuildServerMetricRollups(ctx, store.BuildServerMetricRollupsParams{Period: PeriodDay, Since: since.Truncate(day)})
		if err != nil {
			return fmt.Errorf("build daily server metric rollups: %w", err)
		}
		// Only the server pages read mounts and interfaces, per hour.
		diskHours, err := q.BuildServerDiskRollups(ctx, since.Truncate(time.Hour))
		if err != nil {
			return fmt.Errorf("build hourly server disk rollups: %w", err)
		}
		interfaceHours, err := q.BuildServerInterfaceRollups(ctx, since.Truncate(time.Hour))
		if err != nil {
			return fmt.Errorf("build hourly server interface rollups: %w", err)
		}
		s.log.DebugContext(ctx, "built rollups", "since", since, "hours", hours, "days", days,
			"server_hours", serverHours, "server_days", serverDays, "disk_hours", diskHours, "interface_hours", interfaceHours)
		return nil
	})
}

// PruneResults deletes check results and server samples older than
// retentionDays. It keeps what the next build still reads, so a result or
// sample is always rolled up before it goes. The prune_check_results
// housekeeping job runs it.
func (s *Service) PruneResults(ctx context.Context, retentionDays int) error {
	now := s.now()
	before := now.Add(-time.Duration(retentionDays) * day)
	since, ok, err := rollupSince(ctx, s.q, now)
	if err != nil {
		return fmt.Errorf("prune check results: %w", err)
	}
	// The daily build reads from the start of since's UTC day.
	if keep := since.Truncate(day); ok && keep.Before(before) {
		before = keep
	}
	results, err := pruneInBatches(ctx, func() (int64, error) {
		return s.q.PruneCheckResults(ctx, store.PruneCheckResultsParams{Before: before, Batch: pruneBatch})
	})
	if results > 0 {
		s.log.InfoContext(ctx, "pruned check results", "rows", results, "before", before)
	}
	if err != nil {
		return fmt.Errorf("prune check results: %w", err)
	}
	samples, err := pruneInBatches(ctx, func() (int64, error) {
		return s.q.PruneServerMetrics(ctx, store.PruneServerMetricsParams{Before: before, Batch: pruneBatch})
	})
	if samples > 0 {
		s.log.InfoContext(ctx, "pruned server metrics", "rows", samples, "before", before)
	}
	if err != nil {
		return fmt.Errorf("prune server metrics: %w", err)
	}
	return nil
}

// pruneInBatches runs del, which deletes up to pruneBatch rows, until it
// deletes fewer or ctx ends, and returns how many rows went.
func pruneInBatches(ctx context.Context, del func() (int64, error)) (int64, error) {
	var total int64
	for {
		n, err := del()
		total += n
		if err != nil || n < pruneBatch || ctx.Err() != nil {
			return total, err
		}
	}
}

// PruneRollups deletes hourly and daily rollups, of checks, of response
// times per location and of server metrics (with their mounts and
// interfaces), that start before the UTC day retentionDays ago. The
// prune_check_rollups housekeeping job runs it.
func (s *Service) PruneRollups(ctx context.Context, retentionDays int) error {
	before := s.now().Add(-time.Duration(retentionDays) * day).Truncate(day)
	for _, p := range []struct {
		what  string
		prune func(context.Context, time.Time) (int64, error)
	}{
		{"check rollups", s.q.PruneCheckRollups},
		{"check location rollups", s.q.PruneCheckLocationRollups},
		{"server metric rollups", s.q.PruneServerMetricRollups},
		{"server disk rollups", s.q.PruneServerDiskRollups},
		{"server interface rollups", s.q.PruneServerInterfaceRollups},
	} {
		n, err := p.prune(ctx, before)
		if err != nil {
			return fmt.Errorf("prune %s: %w", p.what, err)
		}
		if n > 0 {
			s.log.InfoContext(ctx, "pruned "+p.what, "rows", n, "before", before)
		}
	}
	return nil
}
