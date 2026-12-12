package transfer

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DirEnv names the directory an uploaded export waits in until it is
// restored. The production stack mounts the transfer volume there, so a big
// upload goes to disk, never to memory, and not into the container's own
// layer.
const DirEnv = "STATUSLY_TRANSFER_DIR"

// uploadPattern names an uploaded export in the transfer directory.
const uploadPattern = "restore-*" + Extension

// The states of a restore in the wizard, in order. Each one's API answer
// says what the page shows.
const (
	stateNone      = "none"      // nothing uploaded
	stateUploaded  = "uploaded"  // a file waits for its passphrase
	stateChecking  = "checking"  // Verify runs
	stateChecked   = "checked"   // the summary waits for the admin to confirm
	stateRestoring = "restoring" // Restore runs
	stateDone      = "done"      // restored; setup is finished
	stateFailed    = "failed"    // the check or the restore failed
)

// Restorer runs a restore from the setup wizard: the admin uploads an
// export, gives its passphrase, checks the summary and confirms. The check
// and the restore run in the background; the page polls the status.
type Restorer struct {
	pool *pgxpool.Pool
	src  Source
	dir  string
	log  *slog.Logger
	// ctx ends when serve stops; a running restore stops with it, and
	// empties the database again.
	ctx context.Context //nolint:containedctx // the lifetime of the background restore

	mu  sync.Mutex
	job *restoreJob
	// uploading is set while a file arrives, so a second upload is refused.
	uploading bool
	// publicURL is this server's own URL, which a direct transfer reports
	// to the old master as where it moved. Nil or empty falls back to the
	// address the wizard was opened at.
	publicURL func() string
}

// restoreJob is the one restore the wizard knows of.
type restoreJob struct {
	file string
	size int64
	// token is the hash of the setup token the file came with. Finishing
	// the restore deletes the stored token, but the status still answers
	// to it, so the page can show the result.
	token      [32]byte
	state      string
	passphrase string
	contents   *Contents
	progress   *Progress
	err        *apiError
	// tooNew is the version that wrote an export too new for this server.
	tooNew string
	// pull is set when the export comes straight from the old master
	// (pull.go) instead of an upload.
	pull *pullJob
}

// NewRestorer returns the wizard's restore. dir holds the upload; leftovers
// of an earlier run are removed.
func NewRestorer(ctx context.Context, pool *pgxpool.Pool, src Source, dir string, logger *slog.Logger) *Restorer {
	if dir == "" {
		dir = os.TempDir()
	}
	if logger == nil {
		logger = slog.Default()
	}
	old, _ := filepath.Glob(filepath.Join(dir, uploadPattern))
	for _, f := range old {
		_ = os.Remove(f)
	}
	return &Restorer{ctx: ctx, pool: pool, src: src, dir: dir, log: logger}
}

// UsePublicURL sets where this server's own URL comes from. Call it before
// serving.
func (s *Restorer) UsePublicURL(f func() string) *Restorer {
	s.publicURL = f
	return s
}

// Routes returns the /api/setup/import routes. wizard is the setup's token
// check (setup.Setup.Wizard): every route needs the setup token and answers
// 404 once setup is finished, except the status, which also answers to the
// token the file came with after the restore finished setup.
//
// The upload is the file itself as the request body, so the browser can
// show its progress and the backend streams it to disk.
func (s *Restorer) Routes(wizard func(http.Handler) http.Handler) map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/setup/import/upload": wizard(http.HandlerFunc(s.serveUpload)),
		"POST /api/setup/import/check":  wizard(http.HandlerFunc(s.serveCheck)),
		"POST /api/setup/import/start":  wizard(http.HandlerFunc(s.serveStart)),
		"DELETE /api/setup/import":      wizard(http.HandlerFunc(s.serveDiscard)),
		"GET /api/setup/import/status":  s.status(wizard(http.HandlerFunc(s.serveStatus))),
		// A direct transfer from the old master, with a transfer code. Its
		// status and discard are the routes above.
		"POST /api/setup/transfer/connect": wizard(http.HandlerFunc(s.serveConnect)),
		"POST /api/setup/transfer/start":   wizard(http.HandlerFunc(s.servePull)),
	}
}

func tokenHash(r *http.Request) [32]byte {
	return sha256.Sum256([]byte(r.Header.Get("X-Setup-Token")))
}

// status answers with the job's state to the token its file came with,
// and sends every other request through the wizard's token check.
func (s *Restorer) status(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		job := s.job
		s.mu.Unlock()
		if job != nil {
			h := tokenHash(r)
			if subtle.ConstantTimeCompare(h[:], job.token[:]) == 1 {
				s.serveStatus(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// statusView is the answer of every restore route.
type statusView struct {
	State    string    `json:"state"`
	Size     int64     `json:"size,omitempty"`
	Summary  *summary  `json:"summary,omitempty"`
	Progress *Progress `json:"progress,omitempty"`
	Error    string    `json:"error,omitempty"`
	Code     string    `json:"code,omitempty"`
	// Version is the version that wrote the export, when it is too new.
	Version string `json:"version,omitempty"`
	// Source is the old master of a direct transfer, and Received the
	// bytes of its stream so far.
	Source   *SourceInfo `json:"source,omitempty"`
	Received int64       `json:"received,omitempty"`
	// ReportFailed means the restore worked, but the old master didn't hear
	// of it: it leaves move mode by itself after a while.
	ReportFailed bool `json:"report_failed,omitempty"`
}

// summary is what the manifest says, for the admin to confirm.
type summary struct {
	SourceURL     string    `json:"source_url"`
	CreatedAt     time.Time `json:"created_at"`
	AppVersion    string    `json:"app_version"`
	SchemaVersion int64     `json:"schema_version"`
	History       bool      `json:"history"`
	Final         bool      `json:"final"`
	Size          int64     `json:"size"`
	Tables        int       `json:"tables"`
	Rows          int64     `json:"rows"`
}

// view is the job's status. Call it with mu held.
func (s *Restorer) view() statusView {
	j := s.job
	if j == nil {
		return statusView{State: stateNone}
	}
	v := statusView{State: j.state, Size: j.size, Progress: j.progress}
	if c := j.contents; c != nil {
		v.Summary = &summary{
			SourceURL: c.Manifest.PublicURL, CreatedAt: c.Manifest.CreatedAt, AppVersion: c.Manifest.AppVersion,
			SchemaVersion: c.Manifest.SchemaVersion, History: c.Manifest.History, Final: c.Manifest.Final, Size: c.Size,
			Tables: len(c.Manifest.Tables), Rows: c.Rows(),
		}
	}
	if j.err != nil {
		v.Error, v.Code, v.Version = j.err.Error, j.err.Code, j.tooNew
	}
	if p := j.pull; p != nil {
		src := p.source
		v.Source, v.Received, v.ReportFailed = &src, p.received.Load(), p.reportFailed
	}
	return v
}

func (s *Restorer) serveStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	v := s.view()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// running reports whether the check or the restore runs. Call it with mu
// held.
func (s *Restorer) running() bool {
	if s.uploading || s.job == nil {
		return s.uploading
	}
	switch s.job.state {
	case stateReceiving, stateChecking, stateRestoring:
		return true
	}
	return false
}

var errRunning = apiError{Error: "A restore is already running. Wait for it to finish.", Code: "restore_running"}

// notEmpty is the answer when the server already has data.
var notEmpty = apiError{
	Error: "This server already has data, such as an admin account. A restore only runs on a fresh install: " +
		"start again with an empty database.",
	Code: "not_empty",
}

// discard removes the job and its file. Call it with mu held.
func (s *Restorer) discard() {
	if s.job != nil {
		if s.job.file != "" {
			_ = os.Remove(s.job.file)
		}
		s.job = nil
	}
}

func (s *Restorer) serveUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.mu.Lock()
	if s.running() {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, errRunning)
		return
	}
	s.uploading = true
	s.discard()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.uploading = false
		s.mu.Unlock()
	}()

	if has, err := HasData(ctx, s.pool); err != nil {
		s.internalError(w, r, err)
		return
	} else if has {
		writeError(w, http.StatusConflict, notEmpty)
		return
	}

	// A big file takes longer than any read deadline.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	f, err := os.CreateTemp(s.dir, uploadPattern)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("make the upload file: %w", err))
		return
	}
	n, err := io.Copy(f, r.Body)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		s.log.WarnContext(ctx, "restore upload failed", "error", err)
		writeError(w, http.StatusBadRequest, apiError{Error: "The upload didn't finish. Try again.", Code: "upload_failed"})
		return
	}
	if n == 0 {
		_ = os.Remove(f.Name())
		writeError(w, http.StatusBadRequest, apiError{Error: "The file is empty.", Code: "file_damaged"})
		return
	}

	s.mu.Lock()
	s.job = &restoreJob{file: f.Name(), size: n, token: tokenHash(r), state: stateUploaded}
	v := s.view()
	s.mu.Unlock()
	s.log.InfoContext(ctx, "export uploaded for a restore", "bytes", n)
	writeJSON(w, http.StatusOK, v)
}

type checkForm struct {
	Passphrase string `json:"passphrase"`
}

func (s *Restorer) serveCheck(w http.ResponseWriter, r *http.Request) {
	var in checkForm
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send the passphrase as JSON."})
		return
	}
	if in.Passphrase == "" {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error: "Enter the passphrase.", Fields: map[string]string{"passphrase": "Enter the passphrase."},
		})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.running():
		writeError(w, http.StatusConflict, errRunning)
		return
	case s.job == nil:
		writeError(w, http.StatusConflict, apiError{Error: "Upload the export first.", Code: "no_upload"})
		return
	}
	j := s.job
	j.state, j.passphrase, j.contents, j.progress, j.err, j.tooNew = stateChecking, in.Passphrase, nil, nil, nil, ""
	go s.check(j)
	writeJSON(w, http.StatusAccepted, s.view())
}

// check runs Verify on the upload.
func (s *Restorer) check(j *restoreJob) {
	c, err := s.verify(j)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		j.state, j.err = stateFailed, s.failure(err)
		if tooNew, ok := errors.AsType[*TooNewError](err); ok {
			j.tooNew = tooNew.AppVersion
		}
		if !errors.Is(err, ErrWrongPassphrase) {
			s.log.Warn("export check failed", "error", err)
		}
		return
	}
	j.state, j.contents = stateChecked, c
}

func (s *Restorer) verify(j *restoreJob) (*Contents, error) {
	f, err := os.Open(j.file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Verify(f, j.passphrase)
}

func (s *Restorer) serveStart(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.running():
		writeError(w, http.StatusConflict, errRunning)
		return
	case s.job == nil || s.job.contents == nil:
		writeError(w, http.StatusConflict, apiError{Error: "Check the export with its passphrase first.", Code: "not_checked"})
		return
	}
	j := s.job
	j.state, j.err = stateRestoring, nil
	j.progress = &Progress{Step: StepPrepare, Tables: len(j.contents.Manifest.Tables)}
	go s.restore(j)
	writeJSON(w, http.StatusAccepted, s.view())
}

// restore runs Restore on the checked upload, and removes the file once it
// is restored. After a failure the file stays, so the admin can try again.
func (s *Restorer) restore(j *restoreJob) {
	start := time.Now()
	err := s.run(j)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		j.state, j.err = stateFailed, s.failure(err)
		s.log.Error("restore failed", "error", err)
		return
	}
	j.state = stateDone
	j.passphrase = ""
	_ = os.Remove(j.file)
	s.log.Info("restore finished", "source", j.contents.Manifest.PublicURL, "tables", len(j.contents.Manifest.Tables),
		"rows", j.contents.Rows(), "duration", time.Since(start).Round(time.Millisecond))
}

func (s *Restorer) run(j *restoreJob) error {
	f, err := os.Open(j.file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return Restore(s.ctx, s.pool, s.src, j.contents, f, RestoreOptions{
		Passphrase: j.passphrase,
		Logger:     s.log,
		Progress: func(p Progress) {
			s.mu.Lock()
			j.progress = &p
			s.mu.Unlock()
		},
	})
}

func (s *Restorer) serveDiscard(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running() {
		writeError(w, http.StatusConflict, errRunning)
		return
	}
	s.discard()
	writeJSON(w, http.StatusOK, s.view())
}

// failure turns an error of the check or the restore into what the page
// shows.
func (s *Restorer) failure(err error) *apiError {
	tooNew, isTooNew := errors.AsType[*TooNewError](err)
	if pe, ok := errors.AsType[*pullError](err); ok {
		return &apiError{Error: pe.Msg, Code: pe.Code}
	}
	switch {
	case errors.Is(err, ErrWrongPassphrase):
		return &apiError{Error: "The passphrase doesn't open this file.", Code: "passphrase_wrong"}
	case isTooNew:
		return &apiError{
			Error: fmt.Sprintf("This export comes from a newer Statusly (%s). Update this server to %s first.", tooNew.AppVersion, tooNew.AppVersion),
			Code:  "export_too_new",
		}
	case errors.Is(err, ErrNotEmpty):
		return &notEmpty
	case errors.Is(err, ErrRestoreRunning):
		return &errRunning
	case errors.Is(err, ErrDamaged):
		detail := strings.TrimPrefix(err.Error(), ErrDamaged.Error()+": ")
		return &apiError{Error: "The file is damaged or not a Statusly export (" + detail + ").", Code: "file_damaged"}
	}
	return &apiError{Error: "The restore failed, and the database is empty again: " + err.Error() + ".", Code: "restore_failed"}
}

func (s *Restorer) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "restore request failed", "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}
