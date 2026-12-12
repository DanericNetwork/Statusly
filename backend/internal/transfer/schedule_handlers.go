package transfer

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// scheduleSettings are the settings of scheduled exports, in the order a
// save writes them: the schedule goes last, so it is only turned on once
// everything else it needs is saved.
var scheduleSettings = []string{
	settings.ExportPassphrase.Name(),
	settings.ExportTime.Name(),
	settings.ExportKeep.Name(),
	settings.ExportIncludeHistory.Name(),
	settings.ExportSchedule.Name(),
}

// scheduleRoutes are the /api/admin/transfer/scheduled routes.
func (s *Service) scheduleRoutes(a *auth.Auth) map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/admin/transfer/scheduled": a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			s.serveSchedule(w, r)
		}),
		"PUT /api/admin/transfer/scheduled": a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			a.RequireCSRF(http.HandlerFunc(s.serveSaveSchedule)).ServeHTTP(w, r)
		}),
		// A plain link, so the browser saves the file as it streams in.
		"GET /api/admin/transfer/scheduled/{file}": a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			s.serveScheduledFile(w, r)
		}),
	}
}

// scheduleView is the answer to GET /api/admin/transfer/scheduled.
type scheduleView struct {
	// Available is false when the server has no export directory.
	Available bool            `json:"available"`
	Settings  []settings.Info `json:"settings"`
	// LastRun is the last scheduled export, good or not, or null.
	LastRun *runView `json:"last_run"`
	// NextRun is when the next one runs, or null while the schedule is off.
	NextRun *time.Time `json:"next_run"`
	// Files are the scheduled exports in the directory, newest first.
	Files []ScheduledFile `json:"files"`
	// FilesError says why the directory couldn't be read.
	FilesError string `json:"files_error,omitempty"`
}

type runView struct {
	StartedAt time.Time `json:"started_at"`
	// FinishedAt is null while it runs.
	FinishedAt *time.Time `json:"finished_at"`
	File       *string    `json:"file"`
	Size       *int64     `json:"size"`
	Error      *string    `json:"error"`
}

func (s *Service) scheduleView(r *http.Request) (scheduleView, error) {
	ctx := r.Context()
	v := scheduleView{Available: s.sched.Dir != "", Files: []ScheduledFile{}}
	for _, key := range scheduleSettings {
		info, err := s.sched.Settings.Describe(key)
		if err != nil {
			return v, err
		}
		v.Settings = append(v.Settings, info)
	}
	q := store.New(s.pool)
	last, err := q.LastScheduledExport(ctx)
	switch {
	case err == nil:
		v.LastRun = &runView{
			StartedAt: last.StartedAt.UTC(), FinishedAt: utc(last.FinishedAt),
			File: last.FileName, Size: last.SizeBytes, Error: last.Error,
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return v, err
	}
	lastStart, lastGood, err := lastRuns(ctx, q)
	if err != nil {
		return v, err
	}
	c := s.scheduleConfig()
	if next := nextRun(c.schedule, c.at, c.loc, s.now(), lastStart, lastGood); next != nil {
		t := next.UTC()
		v.NextRun = &t
	}
	if v.Available {
		files, err := s.listScheduled()
		if err != nil {
			s.log.WarnContext(ctx, "could not read the export directory", "dir", s.sched.Dir, "error", err)
			v.FilesError = err.Error()
		} else {
			v.Files = files
		}
	}
	return v, nil
}

func (s *Service) listScheduled() ([]ScheduledFile, error) {
	root, err := os.OpenRoot(s.sched.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, err := scheduledFiles(root)
	if files == nil {
		files = []ScheduledFile{}
	}
	return files, err
}

func (s *Service) serveSchedule(w http.ResponseWriter, r *http.Request) {
	v, err := s.scheduleView(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// serveSaveSchedule takes {"settings": {"key": value}} like the admin
// settings tabs; null resets a setting to its default. The schedule can
// only be turned on with a passphrase and an export directory: a save
// that would turn it on without them saves nothing.
func (s *Service) serveSaveSchedule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "The request body must be JSON."})
		return
	}
	fields := map[string]string{}
	for key := range in.Settings {
		if !slices.Contains(scheduleSettings, key) {
			fields[key] = "This setting is not part of scheduled exports."
		}
	}
	if len(fields) == 0 {
		s.checkScheduleOn(in.Settings, fields)
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	for _, key := range scheduleSettings {
		value, ok := in.Settings[key]
		if !ok {
			continue
		}
		if key == settings.ExportSchedule.Name() && len(fields) > 0 {
			break // turn it on only once the rest is saved
		}
		err := s.sched.Settings.Set(r.Context(), key, value)
		if msg, ok := settingMessage(err); ok {
			fields[key] = msg
			continue
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	s.serveSchedule(w, r)
}

// checkScheduleOn adds a field error when the save would leave the
// schedule on without a passphrase or without an export directory.
func (s *Service) checkScheduleOn(in map[string]json.RawMessage, fields map[string]string) {
	cfg := s.sched.Settings
	schedule := settings.Get(cfg, settings.ExportSchedule)
	if raw, ok := in[settings.ExportSchedule.Name()]; ok {
		schedule = ScheduleOff // null resets it to the default, off
		var v *string
		if json.Unmarshal(raw, &v) == nil && v != nil {
			schedule = *v
		}
	}
	if schedule == ScheduleOff {
		return
	}
	if s.sched.Dir == "" {
		fields[settings.ExportSchedule.Name()] = "This server has no directory for scheduled exports (" + ExportDirEnv + ")."
		return
	}
	passphrase := settings.Get(cfg, settings.ExportPassphrase)
	if raw, ok := in[settings.ExportPassphrase.Name()]; ok {
		passphrase = ""
		var v *string
		if json.Unmarshal(raw, &v) == nil && v != nil {
			passphrase = *v
		}
	}
	if passphrase == "" {
		fields[settings.ExportPassphrase.Name()] = "Enter a passphrase to turn the schedule on."
	}
}

// settingMessage turns a settings write error into a message for its
// field, as the admin settings tabs do.
func settingMessage(err error) (string, bool) {
	if invalid, ok := errors.AsType[*settings.InvalidError](err); ok {
		return invalid.Err.Error(), true
	}
	switch {
	case errors.Is(err, settings.ErrLocked):
		return "This setting comes from .env and can't be changed here.", true
	case errors.Is(err, settings.ErrMasked):
		return "Enter the new secret, not the masked one.", true
	}
	return "", false
}

// serveScheduledFile sends one scheduled export. Only names a scheduled
// export has are taken, and the file is opened inside the directory.
func (s *Service) serveScheduledFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if s.sched.Dir == "" || !scheduledName.MatchString(name) {
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such export."})
		return
	}
	root, err := os.OpenRoot(s.sched.Dir)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such export."})
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// A big file takes a while: no write deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "transfer request failed", "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong."})
}
