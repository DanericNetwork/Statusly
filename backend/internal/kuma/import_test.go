package kuma

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/dnscheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pingcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/tcpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/configdoc"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/gotify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/ntfy"
	"github.com/DanericNetwork/statusly/backend/internal/notify/slack"
	"github.com/DanericNetwork/statusly/backend/internal/notify/telegram"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

// newService returns the import on an empty database with every monitor
// and channel type serve has, and an agent named edge.
func newService(t *testing.T) (*Service, *pgxpool.Pool) {
	return newServiceMail(t, true)
}

// mailer stands in for the master's mail settings.
type mailer struct{ configured bool }

func (m mailer) Configured() bool                                     { return m.configured }
func (mailer) Render(string, any) (smtpmail.Content, error)           { return smtpmail.Content{}, nil }
func (mailer) Send(context.Context, []string, smtpmail.Content) error { return nil }

func newServiceMail(t *testing.T, mailConfigured bool) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	discard := slog.New(slog.DiscardHandler)
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	checks.Register(tcpcheck.Type, tcpcheck.New())
	checks.Register(pingcheck.Type, pingcheck.New())
	checks.Register(dnscheck.Type, dnscheck.New())
	checks.Register(pushcheck.Type, pushcheck.New())
	docker, err := dockercheck.New("")
	if err != nil {
		t.Fatal(err)
	}
	checks.Register(dockercheck.Type, docker)
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New("test"))
	notifiers.Register(discord.Type, discord.New("test"))
	notifiers.Register(slack.Type, slack.New("test"))
	notifiers.Register(telegram.Type, telegram.New("test"))
	notifiers.Register(ntfy.Type, ntfy.New("test"))
	notifiers.Register(gotify.Type, gotify.New("test"))
	notifiers.Register(email.Type, email.New(mailer{configured: mailConfigured}, func() string { return "UTC" }))
	site := func() string { return "https://status.example.com" }
	d := configdoc.Deps{
		Pool:     pool,
		Monitors: monitor.New(pool, checks, box, site, discard),
		Channels: notification.New(pool, notifiers, box, notification.Config{
			SiteName: func() string { return "Statusly" }, Language: func() string { return "en" }, PublicURL: site, Logger: discard,
		}),
		Pages:   statuspage.New(pool, box, discard),
		Windows: maintenance.New(pool, maintenance.Config{TimeZone: func() string { return "Europe/Amsterdam" }, Logger: discard}),
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO agents (name, created_at, updated_at) VALUES ('edge', now(), now())`); err != nil {
		t.Fatal(err)
	}
	s := New(d, discard)
	s.now = func() time.Time { return today }
	return s, pool
}

// TestImportRealFiles imports each fixture from a real Kuma install: the
// preview and the import take every object the conversion kept, the push
// monitors get URLs, and importing again changes nothing.
func TestImportRealFiles(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			s, _ := newService(t)
			src, err := ReadFile(t.Context(), filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			opts := Options{DockerAgent: "edge", Today: today}
			want := Convert(src, opts)
			objects := len(want.Doc.Monitors) + len(want.Doc.Channels) + len(want.Doc.StatusPages) + len(want.Doc.MaintenanceWindows)

			preview, err := s.Import(t.Context(), src, opts, false)
			if err != nil {
				t.Fatalf("preview: %v", describe(err))
			}
			if preview.Applied || preview.Counts[configdoc.ActionCreate] != objects {
				t.Errorf("preview: applied %v, counts %v, want %d creates", preview.Applied, preview.Counts, objects)
			}
			if len(preview.Warnings) > 0 || len(preview.Secrets) > 0 {
				t.Errorf("preview: warnings %v, secrets %v", preview.Warnings, preview.Secrets)
			}
			if len(preview.Push) != 1 || preview.Push[0].URL != "" || preview.Push[0].Name != "Nightly backup" {
				t.Errorf("preview push = %+v, want Nightly backup without a URL", preview.Push)
			}
			if len(preview.Skipped) == 0 {
				t.Error("preview lists nothing skipped")
			}

			done, err := s.Import(t.Context(), src, opts, true)
			if err != nil {
				t.Fatalf("import: %v", describe(err))
			}
			if !done.Applied || done.Counts[configdoc.ActionCreate] != objects {
				t.Errorf("import: counts %v, want %d creates", done.Counts, objects)
			}
			if len(done.Push) != 1 || !strings.HasPrefix(done.Push[0].URL, "https://status.example.com/api/push/") {
				t.Errorf("import push = %+v, want a URL", done.Push)
			}

			again, err := s.Import(t.Context(), src, opts, true)
			if err != nil {
				t.Fatalf("import again: %v", describe(err))
			}
			if again.Counts[configdoc.ActionUnchanged] != objects {
				t.Errorf("import again: counts %v, want %d unchanged", again.Counts, objects)
			}
		})
	}
}

func describe(err error) string {
	if invalid, ok := errors.AsType[*InvalidError](err); ok {
		b, _ := json.MarshalIndent(invalid.Fields, "", "  ")
		return string(b)
	}
	return err.Error()
}

// TestEmailNotSetUp checks that an SMTP notification is left out, not
// refused with the whole file, while Statusly can't send mail yet.
func TestEmailNotSetUp(t *testing.T) {
	s, _ := newServiceMail(t, false)
	src, err := ReadFile(t.Context(), filepath.Join("testdata", "kuma-1.23.db"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.Import(t.Context(), src, Options{Today: today}, false)
	if err != nil {
		t.Fatalf("preview: %v", describe(err))
	}
	found := false
	for _, sk := range report.Skipped {
		if sk.Name == "Email ops" && strings.Contains(sk.Reason, "Statusly's settings") {
			found = true
		}
	}
	if !found {
		t.Errorf("Email ops isn't skipped: %+v", report.Skipped)
	}
}

// TestImportLeavesOutRefused checks that an object Statusly refuses is
// left out and listed with the reason, and the rest is imported.
func TestImportLeavesOutRefused(t *testing.T) {
	s, _ := newService(t)
	src := Source{Format: FormatBackup, Monitors: []Monitor{
		{ID: 1, Name: "Bad URL", Type: "http", Active: true, Interval: 60, URL: "not a url"},
		{ID: 2, Name: "Good", Type: "http", Active: true, Interval: 60, URL: "https://example.com"},
	}}
	report, err := s.Import(t.Context(), src, Options{Today: today}, true)
	if err != nil {
		t.Fatalf("import: %v", describe(err))
	}
	if report.Counts[configdoc.ActionCreate] != 1 || len(report.Items) != 1 || report.Items[0].Name != "Good" {
		t.Errorf("items = %+v", report.Items)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Name != "Bad URL" ||
		!strings.HasPrefix(report.Skipped[0].Reason, "Statusly refuses it: config.url: ") {
		t.Errorf("skipped = %+v", report.Skipped)
	}
}

func TestRoutes(t *testing.T) {
	s, pool := newService(t)
	a := auth.New(pool, auth.Config{SignupOpen: func() bool { return true }, Logger: slog.New(slog.DiscardHandler)})
	s.TempDir = t.TempDir()
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), s.AdminRoutes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	admin := signIn(t, srv, "boss@example.com")
	member := signIn(t, srv, "member@example.com")
	if _, err := pool.Exec(t.Context(), `UPDATE users SET role = 'admin' WHERE email = 'boss@example.com'`); err != nil {
		t.Fatal(err)
	}
	db, err := os.ReadFile(filepath.Join("testdata", "kuma-2.x.db"))
	if err != nil {
		t.Fatal(err)
	}

	if status, _ := member.do("/api/admin/kuma/import/preview", db); status != http.StatusForbidden {
		t.Errorf("member preview: %d, want 403", status)
	}
	if status, body := admin.do("/api/admin/kuma/import/preview", []byte(`{"format":"statusly.config/v1"}`)); status != http.StatusUnprocessableEntity || !strings.Contains(body, `"not_kuma"`) {
		t.Errorf("not kuma: %d %s", status, body)
	}
	status, body := admin.do("/api/admin/kuma/import/preview", db)
	if status != http.StatusOK || !strings.Contains(body, `"applied":false`) || !strings.Contains(body, `"Redis container"`) ||
		!strings.Contains(body, `"version":"2.x"`) {
		t.Errorf("preview: %d %s", status, body)
	}
	status, body = admin.do("/api/admin/kuma/import?docker_agent=edge", db)
	if status != http.StatusOK || !strings.Contains(body, `"applied":true`) || !strings.Contains(body, `/api/push/`) {
		t.Errorf("import: %d %s", status, body)
	}
	var docker int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM monitors WHERE type = 'docker'`).Scan(&docker); err != nil || docker != 1 {
		t.Errorf("docker monitors = %d (%v), want 1", docker, err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.TempDir, "*")); len(left) > 0 {
		t.Errorf("uploads left behind: %v", left)
	}
}

type browser struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	csrf   string
}

func signIn(t *testing.T, srv *httptest.Server, email string) *browser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{t: t, srv: srv, client: &http.Client{Jar: jar}}
	b.csrf = b.token(http.MethodGet, "/api/auth/csrf", "")
	b.csrf = b.token(http.MethodPost, "/api/auth/signup", `{"email":"`+email+`","password":"correct horse battery"}`)
	if b.csrf == "" {
		t.Fatalf("sign up %s failed", email)
	}
	return b
}

func (b *browser) token(method, path, body string) string {
	req, _ := http.NewRequestWithContext(b.t.Context(), method, b.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if b.csrf != "" {
		req.Header.Set(auth.CSRFHeader, b.csrf)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	tok, _ := out["csrf_token"].(string)
	return tok
}

func (b *browser) do(path string, body []byte) (int, string) {
	b.t.Helper()
	req, _ := http.NewRequestWithContext(b.t.Context(), http.MethodPost, b.srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(auth.CSRFHeader, b.csrf)
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}
