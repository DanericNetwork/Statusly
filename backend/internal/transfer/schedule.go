package transfer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Scheduled exports: a housekeeping job writes a full export into the
// export directory on a schedule, so a recent one is always at hand for a
// move or a full restore. In the production stack that directory is
// BACKUP_DIR/exports, next to the nightly dumps, and the offsite service
// copies it to the bucket too.

// ExportDirEnv names the directory scheduled exports are written to.
// Without it there are no scheduled exports.
const ExportDirEnv = "STATUSLY_EXPORT_DIR"

// The schedules (settings.ExportSchedule).
const (
	ScheduleOff    = "off"
	ScheduleDaily  = "daily"
	ScheduleWeekly = "weekly"
)

// scheduledRunsKept is how many scheduled_exports rows are kept. Only the
// latest ones matter: the schedule and the transfer page read those.
const scheduledRunsKept = 100

// scheduledName matches the name of a scheduled export file, and nothing
// else in the export directory: a download takes no other name.
var scheduledName = regexp.MustCompile(`^statusly-[0-9]{8}T[0-9]{6}Z\` + Extension + `$`)

// scheduledFileName names the scheduled export started at t.
func scheduledFileName(t time.Time) string {
	return "statusly-" + t.UTC().Format("20060102T150405Z") + Extension
}

// Schedule is what scheduled exports need besides the Service's own.
type Schedule struct {
	// Settings holds the export_* settings and the time zone.
	Settings *settings.Store
	// Dir is the export directory; empty means no scheduled exports.
	Dir string
}

// UseSchedule turns on scheduled exports: RunSchedule and the
// /api/admin/transfer/scheduled routes.
func (s *Service) UseSchedule(sc Schedule) *Service {
	s.sched = &sc
	return s
}

// slotAt is the latest time of day at (HH:MM, in loc) that is not after
// now. Days are counted in loc, so daylight saving time doesn't move it.
func slotAt(at string, loc *time.Location, now time.Time) time.Time {
	clock, err := time.Parse("15:04", at)
	if err != nil {
		clock = time.Time{} // midnight; the setting's check keeps this from happening
	}
	local := now.In(loc)
	slot := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, loc)
	if slot.After(now) {
		slot = time.Date(local.Year(), local.Month(), local.Day()-1, clock.Hour(), clock.Minute(), 0, 0, loc)
	}
	return slot
}

// due reports whether a scheduled export is due at now. lastStart is the
// start of the last run, good or not; lastGood that of the last good one.
//
// A daily export runs once at every slot: a failed one is tried again at
// the next. A weekly export runs at the first slot at least six days after
// the last good one, so it keeps a seven-day rhythm, and after a failure
// it is tried again the next day.
func due(schedule, at string, loc *time.Location, now time.Time, lastStart, lastGood *time.Time) bool {
	slot := slotAt(at, loc, now)
	ranThisSlot := lastStart != nil && !lastStart.Before(slot)
	switch schedule {
	case ScheduleDaily:
		return !ranThisSlot
	case ScheduleWeekly:
		weekOld := lastGood == nil || lastGood.Before(slot.AddDate(0, 0, -6))
		return !ranThisSlot && weekOld
	}
	return false
}

// nextRun is when the next scheduled export runs after now, or nil when
// the schedule is off. It is now when one is due.
func nextRun(schedule, at string, loc *time.Location, now time.Time, lastStart, lastGood *time.Time) *time.Time {
	if schedule != ScheduleDaily && schedule != ScheduleWeekly {
		return nil
	}
	if due(schedule, at, loc, now, lastStart, lastGood) {
		return &now
	}
	slot := slotAt(at, loc, now)
	for range 8 {
		local := slot.In(loc)
		slot = time.Date(local.Year(), local.Month(), local.Day()+1, local.Hour(), local.Minute(), 0, 0, loc)
		if due(schedule, at, loc, slot, lastStart, lastGood) {
			return &slot
		}
	}
	return nil
}

// scheduleConfig is the schedule as the settings have it now.
type scheduleConfig struct {
	schedule   string
	at         string
	loc        *time.Location
	keep       int
	history    bool
	passphrase string
}

func (s *Service) scheduleConfig() scheduleConfig {
	cfg := s.sched.Settings
	loc, err := time.LoadLocation(settings.Get(cfg, settings.TimeZone))
	if err != nil {
		loc = time.UTC
	}
	return scheduleConfig{
		schedule:   settings.Get(cfg, settings.ExportSchedule),
		at:         settings.Get(cfg, settings.ExportTime),
		loc:        loc,
		keep:       settings.Get(cfg, settings.ExportKeep),
		history:    settings.Get(cfg, settings.ExportIncludeHistory),
		passphrase: settings.Get(cfg, settings.ExportPassphrase),
	}
}

// lastRuns returns the start of the last scheduled export and of the last
// good one, each nil when there is none.
func lastRuns(ctx context.Context, q *store.Queries) (lastStart, lastGood *time.Time, err error) {
	last, err := q.LastScheduledExport(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	}
	lastStart = &last.StartedAt
	good, err := q.LastGoodScheduledExport(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, nil, err
	default:
		lastGood = &good.StartedAt
	}
	return lastStart, lastGood, nil
}

// RunSchedule writes a scheduled export when one is due. serve runs it as
// a housekeeping job on every tick, so the advisory lock keeps two
// backends from writing one at the same time. A failed export is recorded,
// shown on the transfer page and sent to the default channels; the error
// is returned too, so housekeeping logs it.
func (s *Service) RunSchedule(ctx context.Context) error {
	if s.sched == nil {
		return nil
	}
	c := s.scheduleConfig()
	if c.schedule == ScheduleOff {
		return nil
	}
	q := store.New(s.pool)
	lastStart, lastGood, err := lastRuns(ctx, q)
	if err != nil {
		return fmt.Errorf("read last scheduled export: %w", err)
	}
	if !due(c.schedule, c.at, c.loc, s.now(), lastStart, lastGood) {
		return nil
	}
	// One export at a time: a download from the transfer page waits for
	// nobody, so the schedule waits for it, until the next tick.
	if !s.running.CompareAndSwap(false, true) {
		return nil
	}
	defer s.running.Store(false)

	started := s.now()
	id, err := q.StartScheduledExport(ctx, started)
	if err != nil {
		return fmt.Errorf("record scheduled export: %w", err)
	}
	name, size, runErr := s.writeScheduled(ctx, c, started)

	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if runErr != nil && ctx.Err() != nil {
		// Cut off by a shutdown: not a failure to report. Forget the run,
		// so it runs again after the restart.
		if err := q.DeleteScheduledExport(fctx, id); err != nil {
			return errors.Join(runErr, fmt.Errorf("forget scheduled export: %w", err))
		}
		return runErr
	}
	if err := s.finishScheduled(fctx, id, name, size, runErr); err != nil {
		return errors.Join(runErr, err)
	}
	if runErr != nil {
		return fmt.Errorf("scheduled export: %w", runErr)
	}
	s.log.InfoContext(ctx, "scheduled export written", "file", name, "bytes", size,
		"history", c.history, "duration_ms", s.now().Sub(started).Milliseconds())
	return nil
}

// finishTimeout bounds recording a scheduled export's outcome after the
// context is canceled.
const finishTimeout = 5 * time.Second

// finishScheduled records the outcome and, for a failure, queues the alert
// in the same transaction.
func (s *Service) finishScheduled(ctx context.Context, id int64, name string, size int64, runErr error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("record scheduled export: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	finished := s.now()
	params := store.FinishScheduledExportParams{ID: id, FinishedAt: &finished}
	if runErr != nil {
		msg := runErr.Error()
		params.Error = &msg
		ev := notify.Event{Kind: notify.ExportFailed, At: finished, Reason: msg}
		if err := notification.QueueDefaultChannelsEvent(ctx, q, ev); err != nil {
			return fmt.Errorf("alert about scheduled export: %w", err)
		}
	} else {
		params.FileName, params.SizeBytes = &name, &size
	}
	if err := q.FinishScheduledExport(ctx, params); err != nil {
		return fmt.Errorf("record scheduled export: %w", err)
	}
	if err := q.PruneScheduledExports(ctx, scheduledRunsKept); err != nil {
		return fmt.Errorf("prune scheduled exports: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("record scheduled export: %w", err)
	}
	return nil
}

// writeScheduled writes the export file and then removes the oldest ones
// past c.keep. The file appears under its name only once it is complete.
func (s *Service) writeScheduled(ctx context.Context, c scheduleConfig, started time.Time) (name string, size int64, err error) {
	dir := s.sched.Dir
	switch {
	case dir == "":
		return "", 0, fmt.Errorf("%s is not set, so there is nowhere to write it", ExportDirEnv)
	case c.passphrase == "":
		return "", 0, errors.New("export_passphrase is not set")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", 0, fmt.Errorf("open the export directory: %w", err)
	}
	defer root.Close()
	removePartials(root)

	name = scheduledFileName(started)
	partial := name + ".partial"
	f, err := root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, fmt.Errorf("create the file: %w", err)
	}
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = root.Remove(partial)
		}
	}()
	if _, err := Export(ctx, s.pool, s.src, ExportOptions{Passphrase: c.passphrase, History: c.history}, f); err != nil {
		return "", 0, err
	}
	if err := f.Sync(); err != nil {
		return "", 0, fmt.Errorf("write the file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", 0, fmt.Errorf("write the file: %w", err)
	}
	if err := root.Rename(partial, name); err != nil {
		return "", 0, fmt.Errorf("rename the file: %w", err)
	}
	done = true
	fi, err := root.Stat(name)
	if err != nil {
		return "", 0, fmt.Errorf("check the file: %w", err)
	}
	if err := pruneScheduled(root, c.keep); err != nil {
		// The new file is there; an old one left over is no failure.
		s.log.WarnContext(ctx, "could not remove old scheduled exports", "error", err)
	}
	return name, fi.Size(), nil
}

// removePartials removes partial files left by an export that was cut off.
// The housekeeping lock means no other export is writing one.
func removePartials(root *os.Root) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasSuffix(n, ".partial") && scheduledName.MatchString(strings.TrimSuffix(n, ".partial")) {
			_ = root.Remove(n)
		}
	}
}

// pruneScheduled removes the oldest scheduled exports past keep. Only this
// directory: the copies in the offsite bucket are never removed.
func pruneScheduled(root *os.Root, keep int) error {
	files, err := scheduledFiles(root)
	if err != nil {
		return err
	}
	var errs []error
	for i := keep; i < len(files); i++ {
		if err := root.Remove(files[i].Name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ScheduledFile is one scheduled export in the export directory.
type ScheduledFile struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// scheduledFiles lists the scheduled exports, newest first. The time in
// the name says when each was started, so the names sort by age.
func scheduledFiles(root *os.Root) ([]ScheduledFile, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var out []ScheduledFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !scheduledName.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue // removed meanwhile
		}
		created, err := time.Parse("20060102T150405Z", strings.TrimSuffix(strings.TrimPrefix(e.Name(), "statusly-"), Extension))
		if err != nil {
			created = fi.ModTime()
		}
		out = append(out, ScheduledFile{Name: e.Name(), Size: fi.Size(), CreatedAt: created.UTC()})
	}
	slices.SortFunc(out, func(a, b ScheduledFile) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}
