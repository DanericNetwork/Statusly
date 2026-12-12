package transfer

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

const wizardToken = "the-setup-token"

// fakeWizard stands in for setup.Setup.Wizard: it lets a request through
// with the token while setup isn't finished, and answers 404 after.
func fakeWizard(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var done bool
			_ = pool.QueryRow(r.Context(), `SELECT setup_completed_at IS NOT NULL FROM setup_state`).Scan(&done)
			switch {
			case done:
				http.NotFound(w, r)
			case r.Header.Get("X-Setup-Token") != wizardToken:
				http.Error(w, "token", http.StatusUnauthorized)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

type restoreAPI struct {
	t   *testing.T
	mux *http.ServeMux
	r   *Restorer
}

func newRestoreAPI(t *testing.T, pool *pgxpool.Pool, dir string) restoreAPI {
	t.Helper()
	r := NewRestorer(t.Context(), pool, source(otherBox(t), nil), dir, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	for pattern, h := range r.Routes(fakeWizard(pool)) {
		mux.Handle(pattern, h)
	}
	return restoreAPI{t: t, mux: mux, r: r}
}

func (a restoreAPI) call(method, path, token string, body []byte) (int, statusView) {
	a.t.Helper()
	req := httptest.NewRequestWithContext(a.t.Context(), method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("X-Setup-Token", token)
	}
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	var v statusView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if v.State == "" && v.Error == "" {
		var e apiError
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		v.Error, v.Code = e.Error, e.Code
	}
	return rec.Code, v
}

// wait polls the status until the state is no longer running.
func (a restoreAPI) wait(token string) statusView {
	a.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		code, v := a.call(http.MethodGet, "/api/setup/import/status", token, nil)
		if code != http.StatusOK {
			a.t.Fatalf("status = %d", code)
		}
		if v.State != stateReceiving && v.State != stateChecking && v.State != stateRestoring {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.t.Fatal("the restore didn't finish")
	return statusView{}
}

func passphrase(p string) []byte {
	b, _ := json.Marshal(checkForm{Passphrase: p})
	return b
}

func TestRestoreThroughTheWizard(t *testing.T) {
	file := exported(t, map[string]string{"PUBLIC_URL": "https://old.example.com"})
	pool := dbtest.EmptyDB(t)
	freshInstall(t, pool, otherBox(t))
	dir := t.TempDir()
	api := newRestoreAPI(t, pool, dir)

	if code, _ := api.call(http.MethodPost, "/api/setup/import/upload", "", file); code != http.StatusUnauthorized {
		t.Fatalf("upload without the token = %d, want 401", code)
	}
	if code, v := api.call(http.MethodPost, "/api/setup/import/start", wizardToken, nil); code != http.StatusConflict || v.Code != "not_checked" {
		t.Fatalf("start before an upload = %d %+v", code, v)
	}

	code, v := api.call(http.MethodPost, "/api/setup/import/upload", wizardToken, file)
	if code != http.StatusOK || v.State != stateUploaded || v.Size != int64(len(file)) {
		t.Fatalf("upload = %d %+v", code, v)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, uploadPattern)); len(files) != 1 {
		t.Fatalf("upload files = %v, want one", files)
	}

	// A wrong passphrase fails the check, and the next one can pass it.
	api.call(http.MethodPost, "/api/setup/import/check", wizardToken, passphrase("not the passphrase"))
	if v := api.wait(wizardToken); v.State != stateFailed || v.Code != "passphrase_wrong" {
		t.Fatalf("check with a wrong passphrase = %+v", v)
	}
	if code, _ := api.call(http.MethodPost, "/api/setup/import/check", wizardToken, passphrase(testPassphrase)); code != http.StatusAccepted {
		t.Fatalf("check = %d", code)
	}
	v = api.wait(wizardToken)
	if v.State != stateChecked || v.Summary == nil {
		t.Fatalf("check = %+v", v)
	}
	if s := v.Summary; s.SourceURL != "https://old.example.com" || !s.History || s.Rows == 0 || s.Size != int64(len(file)) {
		t.Errorf("summary = %+v", s)
	}

	if code, _ := api.call(http.MethodPost, "/api/setup/import/start", wizardToken, nil); code != http.StatusAccepted {
		t.Fatalf("start = %d", code)
	}
	v = api.wait(wizardToken)
	if v.State != stateDone {
		t.Fatalf("restore = %+v", v)
	}
	if got := count(t, pool, "monitors"); got != 2 {
		t.Errorf("monitors = %d, want 2", got)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, uploadPattern)); len(files) != 0 {
		t.Errorf("upload files after the restore = %v, want none", files)
	}

	// Setup is finished: the wizard's routes are gone, but the status
	// still answers to the token the file came with.
	if code, _ := api.call(http.MethodPost, "/api/setup/import/upload", wizardToken, file); code != http.StatusNotFound {
		t.Errorf("upload after the restore = %d, want 404", code)
	}
	if code, v := api.call(http.MethodGet, "/api/setup/import/status", wizardToken, nil); code != http.StatusOK || v.State != stateDone {
		t.Errorf("status after the restore = %d %+v", code, v)
	}
	if code, _ := api.call(http.MethodGet, "/api/setup/import/status", "another-token", nil); code != http.StatusNotFound {
		t.Errorf("status with another token = %d, want 404", code)
	}
}

func TestWizardRestoreRefusesADatabaseWithData(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	freshInstall(t, pool, otherBox(t))
	exec(t, pool, `INSERT INTO users (email, password_hash, role) VALUES ('ada@example.com', 'hash', 'admin')`)
	api := newRestoreAPI(t, pool, t.TempDir())
	if code, v := api.call(http.MethodPost, "/api/setup/import/upload", wizardToken, []byte("file")); code != http.StatusConflict || v.Code != "not_empty" {
		t.Fatalf("upload = %d %+v, want 409 not_empty", code, v)
	}
}

func TestWizardRestoreDiscardsTheUpload(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	freshInstall(t, pool, otherBox(t))
	dir := t.TempDir()
	api := newRestoreAPI(t, pool, dir)
	api.call(http.MethodPost, "/api/setup/import/upload", wizardToken, []byte("not an export"))
	api.call(http.MethodPost, "/api/setup/import/check", wizardToken, passphrase(testPassphrase))
	if v := api.wait(wizardToken); v.Code != "file_damaged" || !strings.Contains(v.Error, "damaged") {
		t.Fatalf("check = %+v, want file_damaged", v)
	}
	if code, v := api.call(http.MethodDelete, "/api/setup/import", wizardToken, nil); code != http.StatusOK || v.State != stateNone {
		t.Fatalf("discard = %d %+v", code, v)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, uploadPattern)); len(files) != 0 {
		t.Errorf("upload files after discarding = %v", files)
	}
}

func TestNewRestorerRemovesLeftovers(t *testing.T) {
	dir := t.TempDir()
	left := filepath.Join(dir, "restore-123"+Extension)
	if err := os.WriteFile(left, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	NewRestorer(t.Context(), nil, Source{}, dir, slog.New(slog.DiscardHandler))
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("leftover upload still there: %v", err)
	}
}

func TestWizardRestoreNamesTheVersionToUpdateTo(t *testing.T) {
	file := rewrite(t, exported(t, nil), func(m *Manifest, _ map[string][]byte) {
		m.SchemaVersion += 1000
		m.AppVersion = "v9.9.0"
	})
	pool := dbtest.EmptyDB(t)
	freshInstall(t, pool, otherBox(t))
	api := newRestoreAPI(t, pool, t.TempDir())
	api.call(http.MethodPost, "/api/setup/import/upload", wizardToken, file)
	api.call(http.MethodPost, "/api/setup/import/check", wizardToken, passphrase(testPassphrase))
	if v := api.wait(wizardToken); v.Code != "export_too_new" || v.Version != "v9.9.0" || !strings.Contains(v.Error, "Update this server to v9.9.0") {
		t.Fatalf("check = %+v", v)
	}
}
