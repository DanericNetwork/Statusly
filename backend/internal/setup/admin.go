package setup

import (
	"net/http"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// AdminRoutes returns the /api/admin/settings routes: after setup, admins
// change the wizard's settings there, one tab per step that saves settings.
// The tabs use the wizard's step names, so a new integration step shows up
// in both places. Admins only, with CSRF on writes. The gate keeps them
// closed until setup is finished.
func (s *Setup) AdminRoutes() map[string]http.Handler {
	a := s.cfg.Auth
	write := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/admin/settings": a.RequireAdmin(func(w http.ResponseWriter, r *http.Request, _ auth.User) {
			s.serveTabs(w, r)
		}),
		"PUT /api/admin/settings/{tab}":         write(func(w http.ResponseWriter, r *http.Request, _ auth.User) { s.serveSaveTab(w, r) }),
		"POST /api/admin/settings/test/{thing}": write(s.serveTest),
	}
}

// tabView is one tab as GET /api/admin/settings shows it. Status is the
// step's light: green when it is filled in, amber for an integration that
// isn't set up, red for a required step that isn't.
type tabView struct {
	Name     string          `json:"name"`
	Status   Status          `json:"status"`
	Optional bool            `json:"optional"`
	Settings []settings.Info `json:"settings"`
	Tests    []string        `json:"tests,omitempty"`
}

// tabs are the steps that save settings, in wizard order.
func (s *Setup) tabs() []Step {
	var out []Step
	for _, st := range s.steps {
		if st.savesSettings() {
			out = append(out, st)
		}
	}
	return out
}

func (s *Setup) tab(name string) (Step, bool) {
	st, ok := s.step(name)
	if !ok || !st.savesSettings() {
		return Step{}, false
	}
	return st, true
}

func (s *Setup) serveTabs(w http.ResponseWriter, r *http.Request) {
	tabs := s.tabs()
	out := make([]tabView, 0, len(tabs))
	for _, st := range tabs {
		v, err := s.tabView(r, st)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tabs": out})
}

// serveSaveTab takes {"settings": {"key": value}} like the wizard's steps,
// with the same validation and 422 answer, and returns the tab.
func (s *Setup) serveSaveTab(w http.ResponseWriter, r *http.Request) {
	st, ok := s.tab(r.PathValue("tab"))
	if !ok {
		writeError(w, http.StatusNotFound, apiError{Error: "There is no such tab."})
		return
	}
	if !s.storeSettings(w, r, st) {
		return
	}
	v, err := s.tabView(r, st)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Setup) tabView(r *http.Request, st Step) (tabView, error) {
	v, err := s.view(r.Context(), st, store.SetupState{})
	if err != nil {
		return tabView{}, err
	}
	return tabView{Name: v.Name, Status: v.Status, Optional: v.Optional, Settings: v.Settings, Tests: v.Tests}, nil
}
