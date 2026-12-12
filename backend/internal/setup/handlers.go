package setup

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Routes returns the /api/setup routes. All but the status need the setup
// token and answer 404 once setup is finished.
func (s *Setup) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /api/setup/status":             http.HandlerFunc(s.serveStatus),
		"GET /api/setup":                    s.wizard(s.serveOverview),
		"PUT /api/setup/steps/{step}":       s.wizard(s.serveSaveStep),
		"POST /api/setup/steps/{step}/skip": s.wizard(s.serveSkipStep),
		"POST /api/setup/test/{thing}":      s.wizard(s.serveWizardTest),
		"POST /api/setup/finish":            s.wizard(s.serveFinish),
	}
}

// serveStatus answers whether setup is finished, at any time and without
// the token. The web app uses it to send pages to /setup.
func (s *Setup) serveStatus(w http.ResponseWriter, r *http.Request) {
	done, err := s.Completed(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"completed":      done,
		"token_from_env": s.envToken != "",
	})
}

// Wizard lets a request through to h only while setup runs and with the
// right setup token, as for the wizard's own routes. Other packages mount
// wizard routes with it, such as the restore from an export.
func (s *Setup) Wizard(h http.Handler) http.Handler {
	return s.wizard(func(w http.ResponseWriter, r *http.Request, _ store.SetupState) { h.ServeHTTP(w, r) })
}

// wizard lets a request through to h only while setup runs and with the
// right setup token.
func (s *Setup) wizard(h func(http.ResponseWriter, *http.Request, store.SetupState)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st, ok := s.authorize(w, r)
		if ok {
			h(w, r, st)
		}
	})
}

// authorize checks the setup token. It answers 404 once setup is finished,
// 429 while the wizard is locked after too many wrong tokens (whatever the
// token), and 401 for a missing or wrong one.
func (s *Setup) authorize(w http.ResponseWriter, r *http.Request) (store.SetupState, bool) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	st, err := s.q.GetSetupState(ctx)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read the setup state: %w", err))
		return st, false
	}
	if st.SetupCompletedAt != nil {
		s.done.Store(true)
		writeNotFound(w)
		return st, false
	}
	now := s.now()
	if st.TokenLockedUntil != nil && now.Before(*st.TokenLockedUntil) {
		writeLocked(w, st.TokenLockedUntil.Sub(now))
		return st, false
	}
	sent := r.Header.Get(TokenHeader)
	if sent == "" {
		writeError(w, http.StatusUnauthorized, apiError{Error: "Enter the setup token.", Code: "setup_token_required"})
		return st, false
	}
	want := s.envToken
	if want == "" {
		if want, err = s.storedToken(st); err != nil {
			s.internalError(w, r, err)
			return st, false
		}
	}
	if subtle.ConstantTimeCompare([]byte(sent), []byte(want)) != 1 {
		if err := s.tokenFailed(ctx); err != nil {
			s.internalError(w, r, err)
			return st, false
		}
		writeError(w, http.StatusUnauthorized, apiError{Error: "This setup token is wrong.", Code: "setup_token_invalid"})
		return st, false
	}
	if st.TokenFailures > 0 {
		if err := s.q.ResetSetupTokenFailures(ctx); err != nil {
			s.log.WarnContext(ctx, "could not reset the setup token failures", "error", err)
		}
	}
	return st, true
}

// tokenFailed counts a wrong token. The one that reaches tokenLimit in the
// window locks the wizard for tokenLockout.
func (s *Setup) tokenFailed(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		st, err := q.GetSetupStateForUpdate(ctx)
		if err != nil {
			return fmt.Errorf("read the setup state: %w", err)
		}
		now := s.now()
		failures := int32(1)
		if st.TokenFailedAt != nil && now.Sub(*st.TokenFailedAt) < tokenWindow {
			failures = st.TokenFailures + 1
		}
		var lockedUntil *time.Time
		if failures >= tokenLimit {
			until := now.Add(tokenLockout)
			lockedUntil, failures = &until, 0
			s.log.WarnContext(ctx, "too many wrong setup tokens: the wizard is locked", "until", until)
		}
		return q.SetSetupTokenFailures(ctx, store.SetSetupTokenFailuresParams{
			TokenFailures:    failures,
			TokenFailedAt:    &now,
			TokenLockedUntil: lockedUntil,
		})
	})
}

// writeLocked answers 429 with Retry-After in whole seconds, rounded up.
func writeLocked(w http.ResponseWriter, wait time.Duration) {
	secs := int64((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
	writeError(w, http.StatusTooManyRequests, apiError{
		Error: "Too many wrong setup tokens. Wait a few minutes and try again.",
		Code:  "too_many_attempts",
	})
}

func (s *Setup) serveOverview(w http.ResponseWriter, r *http.Request, st store.SetupState) {
	ov, err := s.overview(r.Context(), st)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// adminForm is the body of PUT /api/setup/steps/admin.
type adminForm struct {
	Email           string `json:"email"`
	Password        string `json:"password"`
	PasswordConfirm string `json:"password_confirm"`
}

// settingsForm is the body of PUT /api/setup/steps/{step} for a step that
// saves settings. A null value resets the setting to its default.
type settingsForm struct {
	Settings map[string]json.RawMessage `json:"settings"`
}

func (s *Setup) serveSaveStep(w http.ResponseWriter, r *http.Request, st store.SetupState) {
	step, ok := s.step(r.PathValue("step"))
	switch {
	case !ok:
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such step."})
	case step.Name == StepAdmin:
		s.saveAdmin(w, r)
	case !step.savesSettings():
		writeError(w, http.StatusBadRequest, apiError{Error: "This step has nothing to save.", Code: "nothing_to_save"})
	default:
		s.saveSettings(w, r, step, st)
	}
}

// saveAdmin makes the first admin account and signs the browser in.
func (s *Setup) saveAdmin(w http.ResponseWriter, r *http.Request) {
	var in adminForm
	if !readJSON(w, r, &in) {
		return
	}
	exists, err := s.cfg.Auth.HasAdmin(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if exists {
		writeAdminExists(w)
		return
	}
	if in.Password != in.PasswordConfirm {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error:  "Check the highlighted fields.",
			Fields: map[string]string{"password_confirm": "The passwords don't match."},
		})
		return
	}
	user, csrf, err := s.cfg.Auth.CreateFirstAdmin(w, r, in.Email, in.Password)
	if fields, ok := errors.AsType[auth.FieldsError](err); ok {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return
	}
	if errors.Is(err, auth.ErrAdminExists) {
		writeAdminExists(w)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "first admin account made", "user_id", user.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"user": user, "csrf_token": csrf})
}

func writeAdminExists(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, apiError{Error: "An admin account already exists.", Code: "admin_exists"})
}

// saveSettings saves every valid value it is sent, even when others are
// not; those come back in fields with 422.
func (s *Setup) saveSettings(w http.ResponseWriter, r *http.Request, step Step, st store.SetupState) {
	if !s.storeSettings(w, r, step) {
		return
	}
	if slices.Contains(st.SkippedSteps, step.Name) {
		if err := s.q.UnskipSetupStep(r.Context(), step.Name); err != nil {
			s.internalError(w, r, fmt.Errorf("unskip step: %w", err))
			return
		}
		st.SkippedSteps = slices.DeleteFunc(st.SkippedSteps, func(n string) bool { return n == step.Name })
	}
	s.writeStep(w, r, step, st)
}

// storeSettings reads a settingsForm and saves every valid value in it, even
// when others are not: those come back in fields with 422. It returns true
// when everything was saved; otherwise it has answered.
func (s *Setup) storeSettings(w http.ResponseWriter, r *http.Request, step Step) bool {
	var in settingsForm
	if !readJSON(w, r, &in) {
		return false
	}
	keys := make([]string, 0, len(in.Settings))
	for k := range in.Settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	fields := map[string]string{}
	for _, key := range keys {
		if !slices.Contains(step.Settings, key) {
			fields[key] = "This setting is not part of this step."
			continue
		}
		err := s.cfg.Settings.Set(r.Context(), key, in.Settings[key])
		if msg, ok := fieldMessage(err); ok {
			fields[key] = msg
			continue
		}
		if err != nil {
			s.internalError(w, r, err)
			return false
		}
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "Check the highlighted fields.", Fields: fields})
		return false
	}
	return true
}

// fieldMessage turns a settings write error into a message for its field.
func fieldMessage(err error) (string, bool) {
	if invalid, ok := errors.AsType[*settings.InvalidError](err); ok {
		return invalid.Err.Error(), true
	}
	switch {
	case errors.Is(err, settings.ErrLocked):
		return "This setting comes from .env and can't be changed here.", true
	case errors.Is(err, settings.ErrMasked):
		return "Enter the new secret, not the masked one.", true
	case errors.Is(err, settings.ErrUnknown):
		return "There is no such setting.", true
	}
	return "", false
}

func (s *Setup) writeStep(w http.ResponseWriter, r *http.Request, step Step, st store.SetupState) {
	v, err := s.view(r.Context(), step, st)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Setup) serveSkipStep(w http.ResponseWriter, r *http.Request, st store.SetupState) {
	step, ok := s.step(r.PathValue("step"))
	if !ok {
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such step."})
		return
	}
	if !step.Optional {
		writeError(w, http.StatusConflict, apiError{Error: "This step can't be skipped.", Code: "step_required"})
		return
	}
	if err := s.q.SkipSetupStep(r.Context(), step.Name); err != nil {
		s.internalError(w, r, fmt.Errorf("skip step: %w", err))
		return
	}
	if !slices.Contains(st.SkippedSteps, step.Name) {
		st.SkippedSteps = append(st.SkippedSteps, step.Name)
	}
	s.writeStep(w, r, step, st)
}

// serveWizardTest runs a test button for the admin this browser is signed
// in as. The admin step signs the browser in, but the token may have been
// entered in another browser since; the test then runs for the first
// admin.
func (s *Setup) serveWizardTest(w http.ResponseWriter, r *http.Request, _ store.SetupState) {
	u, ok, err := s.cfg.Auth.SessionUser(r)
	if err == nil && (!ok || !u.IsAdmin()) {
		u, ok, err = s.cfg.Auth.FirstAdmin(r.Context())
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !ok {
		writeError(w, http.StatusConflict, apiError{Error: "Make the admin account first.", Code: "admin_required"})
		return
	}
	s.serveTest(w, r, u)
}

// serveTest runs a test button: {"ok": true}, or {"ok": false, "error"}
// when the test fails, or 409 when it can't run yet.
func (s *Setup) serveTest(w http.ResponseWriter, r *http.Request, admin auth.User) {
	test, ok := s.cfg.Tests[r.PathValue("thing")]
	if !ok {
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such test."})
		return
	}
	err := test(r.Context(), admin)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, ErrCannotTest):
		writeError(w, http.StatusConflict, apiError{Error: err.Error(), Code: "test_not_ready"})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
	}
}

// serveFinish ends setup once no step is red: it records when, deletes the
// stored token and opens the gate.
func (s *Setup) serveFinish(w http.ResponseWriter, r *http.Request, st store.SetupState) {
	ov, err := s.overview(r.Context(), st)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var red []string
	for _, v := range ov.Steps {
		if v.Status == StatusRed && v.Name != StepReview {
			red = append(red, v.Name)
		}
	}
	if len(red) > 0 {
		writeError(w, http.StatusConflict, apiError{Error: "Finish the steps marked red first.", Code: "setup_incomplete", Steps: red})
		return
	}
	if _, err := s.q.FinishSetup(r.Context(), s.now()); err != nil {
		s.internalError(w, r, fmt.Errorf("finish setup: %w", err))
		return
	}
	s.done.Store(true)
	s.log.InfoContext(r.Context(), "setup finished")
	writeJSON(w, http.StatusOK, map[string]bool{"completed": true})
}
