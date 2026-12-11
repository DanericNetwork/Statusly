package setup

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

// finished runs the wizard to the end with the admin signed in on e.client,
// and returns the admin's CSRF token.
func (e *env) finished() string {
	e.t.Helper()
	a := e.wizard(http.MethodPut, "/api/setup/steps/admin", adminForm{
		Email: "admin@example.com", Password: adminPassword, PasswordConfirm: adminPassword,
	})
	want(e.t, a, http.StatusCreated)
	e.fillSite()
	want(e.t, e.wizard(http.MethodPost, "/api/setup/finish", nil), http.StatusOK)
	csrf, _ := a.body["csrf_token"].(string)
	return csrf
}

// member signs up a member in a new browser and returns it with its CSRF
// token. Sign-up must be open.
func (e *env) member() (*http.Client, string) {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	a := e.doWith(c, http.MethodGet, "/api/auth/csrf", "", nil)
	want(e.t, a, http.StatusOK)
	a = e.doWith(c, http.MethodPost, "/api/auth/signup", "", map[string]string{
		"email": "member@example.com", "password": adminPassword,
	}, auth.CSRFHeader, a.body["csrf_token"].(string))
	want(e.t, a, http.StatusCreated)
	return c, a.body["csrf_token"].(string)
}

func tabOf(t *testing.T, a answer, name string) map[string]any {
	t.Helper()
	tabs, _ := a.body["tabs"].([]any)
	for _, tab := range tabs {
		if m, _ := tab.(map[string]any); m["name"] == name {
			return m
		}
	}
	t.Fatalf("no tab %q in %v", name, a.body)
	return nil
}

func settingOf(t *testing.T, tab map[string]any, key string) map[string]any {
	t.Helper()
	list, _ := tab["settings"].([]any)
	for _, s := range list {
		if m, _ := s.(map[string]any); m["key"] == key {
			return m
		}
	}
	t.Fatalf("no setting %q in %v", key, tab)
	return nil
}

func TestAdminSettingsAreClosedDuringSetup(t *testing.T) {
	e := newEnv(t)
	want(t, e.do(http.MethodGet, "/api/admin/settings", "", nil), http.StatusServiceUnavailable)
}

func TestAdminSettings(t *testing.T) {
	var testedFor string
	e := newEnv(t, withConfig(func(c *Config) {
		c.Integrations = []Step{{Name: "chat", Settings: []string{settings.LogLevel.Name()}, Tests: []string{"chat"}}}
		c.Tests = map[string]Test{"chat": func(_ context.Context, admin auth.User) error { testedFor = admin.Email; return nil }}
	}))
	csrf := e.finished()

	// One tab per step that saves settings, in wizard order.
	a := e.do(http.MethodGet, "/api/admin/settings", "", nil)
	want(t, a, http.StatusOK)
	tabs, _ := a.body["tabs"].([]any)
	if len(tabs) != 2 || tabs[0].(map[string]any)["name"] != StepSite || tabs[1].(map[string]any)["name"] != "chat" {
		t.Fatalf("tabs %v", a.body)
	}
	if chat := tabOf(t, a, "chat"); chat["optional"] != true || chat["tests"].([]any)[0] != "chat" {
		t.Errorf("chat tab %v", chat)
	}
	if url := settingOf(t, tabOf(t, a, StepSite), "public_url"); url["value"] != "https://status.example.com" || url["source"] != "db" {
		t.Errorf("public_url %v", url)
	}

	// Writes need the CSRF token.
	put := func(tab string, values map[string]any, header ...string) answer {
		return e.do(http.MethodPut, "/api/admin/settings/"+tab, "", map[string]any{"settings": values}, header...)
	}
	a = put(StepSite, map[string]any{"site_name": "Acme status"})
	want(t, a, http.StatusForbidden)
	if a.body["code"] != "csrf_invalid" {
		t.Errorf("no csrf: %v", a.body)
	}

	// A new site name applies at once.
	a = put(StepSite, map[string]any{"site_name": "Acme status"}, auth.CSRFHeader, csrf)
	want(t, a, http.StatusOK)
	if a.body["name"] != StepSite || settingOf(t, a.body, "site_name")["value"] != "Acme status" {
		t.Errorf("saved tab %v", a.body)
	}
	if opts := e.do(http.MethodGet, "/api/auth/options", "", nil); opts.body["site_name"] != "Acme status" {
		t.Errorf("options %v", opts.body)
	}

	// The same validation and 422 as the wizard; valid values still save.
	a = put(StepSite, map[string]any{"public_url": "ftp://x", "noindex": true, "log_level": "debug"}, auth.CSRFHeader, csrf)
	want(t, a, http.StatusUnprocessableEntity)
	fields, _ := a.body["fields"].(map[string]any)
	if fields["public_url"] == nil || fields["log_level"] != "This setting is not part of this step." || fields["noindex"] != nil {
		t.Errorf("fields %v", a.body)
	}
	if !settings.Get(e.cfg, settings.NoIndex) {
		t.Error("noindex was not saved")
	}

	want(t, put("nope", map[string]any{}, auth.CSRFHeader, csrf), http.StatusNotFound)
	want(t, put(StepAdmin, map[string]any{}, auth.CSRFHeader, csrf), http.StatusNotFound)
	want(t, put(StepReview, map[string]any{}, auth.CSRFHeader, csrf), http.StatusNotFound)

	// Test buttons.
	want(t, e.do(http.MethodPost, "/api/admin/settings/test/chat", "", nil), http.StatusForbidden)
	a = e.do(http.MethodPost, "/api/admin/settings/test/chat", "", nil, auth.CSRFHeader, csrf)
	want(t, a, http.StatusOK)
	if a.body["ok"] != true || testedFor != "admin@example.com" {
		t.Errorf("test %v for %q", a.body, testedFor)
	}
	want(t, e.do(http.MethodPost, "/api/admin/settings/test/nope", "", nil, auth.CSRFHeader, csrf), http.StatusNotFound)
}

func TestAdminSettingsAreForAdmins(t *testing.T) {
	e := newEnv(t)
	csrf := e.finished()
	want(t, e.do(http.MethodPut, "/api/admin/settings/site", "", map[string]any{
		"settings": map[string]any{"signup_open": true},
	}, auth.CSRFHeader, csrf), http.StatusOK)

	c, memberCSRF := e.member()
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/settings"},
		{http.MethodPut, "/api/admin/settings/site"},
		{http.MethodPost, "/api/admin/settings/test/chat"},
	} {
		a := e.doWith(c, r.method, r.path, "", map[string]any{"settings": map[string]any{"site_name": "Mine"}}, auth.CSRFHeader, memberCSRF)
		want(t, a, http.StatusForbidden)
		if a.body["code"] != "admin_only" {
			t.Errorf("%s %s: %v", r.method, r.path, a.body)
		}
	}
	if settings.Get(e.cfg, settings.SiteName) != "Statusly" {
		t.Error("a member changed the site name")
	}

	// Signed out.
	jar, _ := cookiejar.New(nil)
	want(t, e.doWith(&http.Client{Jar: jar}, http.MethodGet, "/api/admin/settings", "", nil), http.StatusUnauthorized)
}

func TestLockedSettingsCantChange(t *testing.T) {
	e := newEnv(t, withEnv("SITE_NAME", "From env"))
	csrf := e.finished()

	a := e.do(http.MethodGet, "/api/admin/settings", "", nil)
	name := settingOf(t, tabOf(t, a, StepSite), "site_name")
	if name["locked"] != true || name["source"] != "env" || name["value"] != "From env" {
		t.Errorf("site_name %v", name)
	}

	for _, v := range []any{"Other", nil} {
		a = e.do(http.MethodPut, "/api/admin/settings/site", "", map[string]any{"settings": map[string]any{"site_name": v}}, auth.CSRFHeader, csrf)
		want(t, a, http.StatusUnprocessableEntity)
		if fields, _ := a.body["fields"].(map[string]any); fields["site_name"] != "This setting comes from .env and can't be changed here." {
			t.Errorf("locked %v: %v", v, a.body)
		}
	}
	if got := settings.Get(e.cfg, settings.SiteName); got != "From env" {
		t.Errorf("site name %q", got)
	}
}
