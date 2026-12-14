package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/discord"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

func TestRef(t *testing.T) {
	cases := map[string]string{
		"API health":             "api-health",
		"  Überwachung -- DB ":   "uberwachung-db",
		"café/menu (prod)":       "cafe-menu-prod",
		"!!!":                    "monitor",
		"":                       "monitor",
		strings.Repeat("ab", 40): strings.Repeat("ab", 31) + "a",
	}
	for name, want := range cases {
		if got := Ref(name, "monitor"); got != want {
			t.Errorf("Ref(%q) = %q, want %q", name, got, want)
		}
	}
	got := Refs([]string{"API", "api", "Web", "API"}, "monitor")
	want := []string{"api", "api-2", "web", "api-3"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Refs = %v, want %v", got, want)
	}
	for ref, fits := range map[string]bool{"api": true, "api-2": true, "api-10": true, "api-1": false, "api-02": false, "apis": false} {
		if refFits(ref, "API", "monitor") != fits {
			t.Errorf("refFits(%q, API) = %v, want %v", ref, !fits, fits)
		}
	}
}

func TestParseProblems(t *testing.T) {
	cases := []struct {
		name, file string
		want       map[string]string // path: part of the message
	}{
		{"not JSON", `{"format": `, map[string]string{"$": "ends too soon"}},
		{"not an object", `[1, 2]`, map[string]string{"$": "Write an object"}},
		{"two documents", `{"format": "statusly.config/v1"} {}`, map[string]string{"$": "nothing after it"}},
		{"wrong format", `{"format": "statusly.config/v0"}`, map[string]string{"$.format": "statusly.config/v1"}},
		{"unknown field", `{"format": "statusly.config/v1", "monitors": [{"ref": "a", "name": "A", "type": "http", "colour": 1}]}`,
			map[string]string{"$.monitors[0].colour": "isn't part of the format"}},
		{"wrong type", `{"format": "statusly.config/v1", "monitors": [{"ref": "a", "name": "A", "interval_seconds": "60"}]}`,
			map[string]string{"$.monitors[0].interval_seconds": "a whole number"}},
		{"list expected", `{"format": "statusly.config/v1", "channels": {}}`, map[string]string{"$.channels": "a list"}},
		{"refs", `{"format": "statusly.config/v1",
			"monitors": [{"ref": "", "name": "API"}, {"ref": "web", "name": "Web"}, {"ref": "web", "name": "Web"}, {"ref": "db", "name": "Database"}],
			"status_pages": [{"ref": "status", "title": "A"}, {"ref": "Status", "title": "B"}]}`,
			map[string]string{
				"$.monitors[0].ref":     `such as "api"`,
				"$.monitors[2].ref":     "Another monitor",
				"$.monitors[3].ref":     `"database"`,
				"$.status_pages[1].ref": "Another page",
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.file))
			invalid, ok := errors.AsType[*InvalidError](err)
			if !ok {
				t.Fatalf("Parse: %v, want an *InvalidError", err)
			}
			for path, part := range c.want {
				if !strings.Contains(invalid.Fields[path], part) {
					t.Errorf("fields[%q] = %q, want it to mention %q (all: %v)", path, invalid.Fields[path], part, invalid.Fields)
				}
			}
			if len(invalid.Fields) != len(c.want) {
				t.Errorf("fields = %v, want only %v", invalid.Fields, c.want)
			}
		})
	}
}

func TestUnwrapSecrets(t *testing.T) {
	paths := []string{"basic_auth.password", "token"}
	out, open, fields, err := unwrapSecrets(json.RawMessage(
		`{"url": "https://a", "basic_auth": {"username": "u", "password": {"secret": true, "value": "p"}}, "token": {"secret": true, "value": null}}`), paths)
	if err != nil || fields != nil {
		t.Fatalf("unwrapSecrets: %v %v", fields, err)
	}
	if string(out) != `{"basic_auth":{"password":"p","username":"u"},"url":"https://a"}` {
		t.Errorf("config = %s", out)
	}
	if strings.Join(open, ",") != "token" {
		t.Errorf("open = %v, want [token]", open)
	}

	_, _, fields, _ = unwrapSecrets(json.RawMessage(`{"url": {"secret": true, "value": null}, "token": 5}`), paths)
	if fields["url"] == "" || fields["token"] == "" || len(fields) != 2 {
		t.Errorf("fields = %v, want url and token", fields)
	}
}

// env is an instance with real monitor and channel types.
type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	d    Deps
}

func newEnv(t *testing.T, agents ...string) *env {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	discard := slog.New(slog.DiscardHandler)
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New("test"))
	notifiers.Register(discord.Type, discord.New("test"))
	site := func() string { return "https://status.example.com" }
	e := &env{t: t, pool: pool, d: Deps{
		Pool:     pool,
		Monitors: monitor.New(pool, checks, box, site, discard),
		Channels: notification.New(pool, notifiers, box, notification.Config{
			SiteName: func() string { return "Statusly" }, Language: func() string { return "en" }, PublicURL: site, Logger: discard,
		}),
		Pages:   statuspage.New(pool, box, discard),
		Windows: maintenance.New(pool, maintenance.Config{TimeZone: func() string { return "Europe/Amsterdam" }, Logger: discard}),
	}}
	for _, name := range agents {
		e.exec(`INSERT INTO agents (name, created_at, updated_at) VALUES ($1, now(), now())`, name)
	}
	return e
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) importFile(file string, apply bool) (Report, error) {
	e.t.Helper()
	doc, err := Parse([]byte(file))
	if err != nil {
		return Report{}, err
	}
	return Import(e.t.Context(), e.d, doc, apply)
}

func (e *env) mustImport(file string, apply bool) Report {
	e.t.Helper()
	r, err := e.importFile(file, apply)
	if err != nil {
		if invalid, ok := errors.AsType[*InvalidError](err); ok {
			e.t.Fatalf("import refused: %v", invalid.Fields)
		}
		e.t.Fatal(err)
	}
	return r
}

func (e *env) export() string {
	e.t.Helper()
	doc, err := Export(e.t.Context(), e.d)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := Encode(doc)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(out)
}

// seedFile is a hand-written file: most fields left to their defaults.
const seedFile = `{
  "format": "statusly.config/v1",
  "channels": [
    {"ref": "ops-hook", "name": "Ops hook", "type": "webhook",
     "config": {"url": "https://hooks.example.com/ops", "secret": {"secret": true, "value": "s3cret"}}, "is_default": true},
    {"ref": "team-discord", "name": "Team Discord", "type": "discord",
     "config": {"url": "https://discord.com/api/webhooks/123/abc"}}
  ],
  "monitors": [
    {"ref": "api", "name": "API", "type": "http",
     "config": {"url": "https://api.example.com/health", "basic_auth": {"username": "probe", "password": "hunter2"}},
     "interval_seconds": 30, "tags": ["prod", "api"], "master": true, "agents": ["Amsterdam"],
     "confirmation": "any", "channels": ["ops-hook", "team-discord"]},
    {"ref": "api-2", "name": "API", "type": "http", "config": {"url": "https://api2.example.com"}, "paused": true},
    {"ref": "website-shop", "name": "Website & shop", "type": "http", "config": {"url": "https://example.com"}, "channels": [],
     "public_url": "https://shop.example.com"}
  ],
  "status_pages": [
    {"ref": "public", "title": "Example status", "accent_color": "#336699", "published": true,
     "custom_css": ".sl-page { --sl-radius: 0; }", "allow_external_resources": true,
     "header_html": "<a href=\"https://example.com\" onclick=\"alert(1)\">Home</a>",
     "footer_text": "Questions? Mail us & we'll answer.",
     "groups": [
       {"name": "Services", "monitors": [{"monitor": "api", "display_name": "Public API"}, {"monitor": "website-shop"}]},
       {"name": "", "monitors": [{"monitor": "api-2"}]}
     ]}
  ],
  "maintenance_windows": [
    {"ref": "weekly-patching", "title": "Weekly patching", "recurrence": "weekly", "starts_at": "2026-12-14T02:00",
     "duration_minutes": 60, "monitors": ["website-shop"], "agents": ["amsterdam"]}
  ]
}`

func TestExportImportRoundTrip(t *testing.T) {
	a := newEnv(t, "Amsterdam")
	r := a.mustImport(seedFile, true)
	if r.Counts[ActionCreate] != 7 || len(r.Warnings) != 0 || len(r.Secrets) != 0 {
		t.Fatalf("seed: %+v", r)
	}
	exported := a.export()

	var doc Document
	if err := json.Unmarshal([]byte(exported), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Monitors) != 3 || len(doc.Channels) != 2 || len(doc.StatusPages) != 1 || len(doc.MaintenanceWindows) != 1 {
		t.Fatalf("export: %s", exported)
	}
	api := doc.Monitors[0]
	if api.Ref != "api" || !*api.Master || strings.Join(*api.Agents, ",") != "Amsterdam" || *api.IntervalSeconds != 30 ||
		strings.Join(*api.Channels, ",") != "ops-hook,team-discord" || *api.Confirmation != "any" {
		t.Errorf("api monitor: %+v", api)
	}
	// Secrets come out as markers, never as values.
	for _, secret := range []string{"hunter2", "s3cret", "discord.com"} {
		if strings.Contains(exported, secret) {
			t.Errorf("the export holds the secret %q", secret)
		}
	}
	if !strings.Contains(exported, `"password": {
            "secret": true,
            "value": null
          }`) {
		t.Errorf("no secret marker for the password:\n%s", exported)
	}
	if !strings.Contains(exported, `"name": "Website & shop"`) {
		t.Error("& is escaped in the export")
	}
	if !*doc.Monitors[1].Paused || doc.Monitors[1].Ref != "api-2" {
		t.Errorf("api-2: %+v", doc.Monitors[1])
	}
	if u := doc.Monitors[2].PublicURL; u == nil || *u != "https://shop.example.com" || doc.Monitors[0].PublicURL != nil {
		t.Errorf("public_url: %v, %v", doc.Monitors[2].PublicURL, doc.Monitors[0].PublicURL)
	}
	w := doc.MaintenanceWindows[0]
	if w.StartsAt != "2026-12-14T02:00" || w.Weekdays == nil || len(*w.Weekdays) != 1 || (*w.Weekdays)[0] != 1 ||
		strings.Join(*w.Agents, ",") != "Amsterdam" || *w.Master || *w.TimeZone != "Europe/Amsterdam" {
		t.Errorf("window: %+v", w)
	}

	// The header is sanitized; the old footer_text comes out as footer_html.
	page := doc.StatusPages[0]
	if page.HeaderHTML == nil || *page.HeaderHTML != `<a href="https://example.com" rel="nofollow noopener" target="_blank">Home</a>` {
		t.Errorf("header_html: %v", page.HeaderHTML)
	}
	if page.FooterHTML == nil || *page.FooterHTML != "Questions? Mail us &amp; we&#39;ll answer." || page.FooterText != nil {
		t.Errorf("footer_html %v, footer_text %v", page.FooterHTML, page.FooterText)
	}

	t.Run("into another instance, the preview lists the secrets", func(t *testing.T) {
		b := newEnv(t, "amsterdam")
		r := b.mustImport(exported, false)
		if r.Applied || r.Counts[ActionCreate] != 6 || r.Counts[ActionSkip] != 1 {
			t.Fatalf("preview counts: %v", r.Counts)
		}
		var open []string
		for _, s := range r.Secrets {
			open = append(open, s.Kind+" "+s.Ref+" "+s.Path+" at "+s.At)
		}
		want := []string{
			"channel ops-hook secret at $.channels[0].config.secret",
			"channel team-discord url at $.channels[1].config.url",
			"monitor api basic_auth.password at $.monitors[0].config.basic_auth.password",
		}
		if strings.Join(open, "\n") != strings.Join(want, "\n") {
			t.Errorf("secrets:\n%s\nwant:\n%s", strings.Join(open, "\n"), strings.Join(want, "\n"))
		}
		// The Discord channel can't be made without its URL, so the monitor
		// leaves it out, and says so.
		if len(r.Warnings) != 2 || r.Warnings[1].At != "$.monitors[0].channels[1]" {
			t.Errorf("warnings: %+v", r.Warnings)
		}
		if got := b.export(); strings.Contains(got, `"ref": "api"`) {
			t.Error("the preview wrote to the instance")
		}
	})

	t.Run("with the secrets filled in, it gives the same config", func(t *testing.T) {
		b := newEnv(t, "amsterdam")
		filled := edit(t, exported, func(doc *Document) {
			setConfig(t, &doc.Channels[1].Config, "url", Secret{Secret: true, Value: new("https://discord.com/api/webhooks/123/abc")})
			setConfig(t, &doc.Channels[0].Config, "secret", "other")
		})
		r := b.mustImport(filled, true)
		if !r.Applied || r.Counts[ActionCreate] != 7 || len(r.Warnings) != 0 {
			t.Fatalf("import: %+v", r)
		}
		if len(r.Secrets) != 1 || r.Secrets[0].Path != "basic_auth.password" {
			t.Errorf("secrets: %+v", r.Secrets)
		}
		// The agent's name differs in case only: the export uses B's.
		got := strings.ReplaceAll(b.export(), `"amsterdam"`, `"Amsterdam"`)
		// The monitor password wasn't filled in, so B has none.
		want := edit(t, exported, func(doc *Document) {
			setConfig(t, &doc.Monitors[0].Config, "basic_auth", map[string]any{"username": "probe"})
		})
		if got != want {
			t.Errorf("export of B differs from A:\n--- B\n%s\n--- A\n%s", got, want)
		}
		var stored string
		if err := b.pool.QueryRow(t.Context(), `SELECT config::text FROM notification_channels WHERE type = 'discord'`).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stored, "discord.com") {
			t.Errorf("the secret is stored in plain: %s", stored)
		}
	})
}

// edit changes a file through its Document and encodes it again.
func edit(t *testing.T, file string, f func(doc *Document)) string {
	t.Helper()
	var doc Document
	if err := json.Unmarshal([]byte(file), &doc); err != nil {
		t.Fatal(err)
	}
	f(&doc)
	out, err := Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// setConfig sets one top-level setting of a config.
func setConfig(t *testing.T, config *json.RawMessage, key string, value any) {
	t.Helper()
	m, err := decodeObject(*config)
	if err != nil {
		t.Fatal(err)
	}
	m[key] = value
	*config = mustJSON(m)
}

func TestImportTwiceChangesNothing(t *testing.T) {
	e := newEnv(t, "Amsterdam")
	e.mustImport(seedFile, true)
	stamps := func() string {
		var s string
		err := e.pool.QueryRow(t.Context(), `SELECT concat_ws(',',
			(SELECT string_agg(updated_at::text || status, ',' ORDER BY id) FROM monitors),
			(SELECT string_agg(updated_at::text, ',' ORDER BY id) FROM notification_channels),
			(SELECT string_agg(updated_at::text, ',' ORDER BY id) FROM status_pages),
			(SELECT string_agg(updated_at::text, ',' ORDER BY id) FROM maintenance_windows),
			(SELECT count(*) FROM monitor_events))`).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := stamps()
	for _, file := range []string{seedFile, e.export()} {
		r := e.mustImport(file, true)
		if r.Counts[ActionUnchanged] != 7 || len(r.Counts) != 1 {
			t.Errorf("second import: %v", r.Counts)
		}
	}
	if after := stamps(); after != before {
		t.Errorf("a second import changed rows:\n%s\n%s", before, after)
	}

	t.Run("a change is an update", func(t *testing.T) {
		changed := strings.Replace(seedFile, `"interval_seconds": 30`, `"interval_seconds": 45`, 1)
		changed = strings.Replace(changed, `{"monitor": "website-shop"}`, `{"monitor": "website-shop", "display_name": "Shop"}`, 1)
		r := e.mustImport(changed, true)
		var updated []string
		for _, it := range r.Items {
			if it.Action == ActionUpdate {
				updated = append(updated, it.Kind+" "+it.Ref)
			}
		}
		if strings.Join(updated, ",") != "monitor api,status_page public" {
			t.Errorf("updated: %v", updated)
		}
	})
}

func TestImportProblems(t *testing.T) {
	e := newEnv(t)
	_, err := e.importFile(`{"format": "statusly.config/v1",
		"channels": [{"ref": "x", "name": "X", "type": "pager"}],
		"monitors": [
			{"ref": "ok", "name": "OK", "type": "http", "config": {"url": "https://example.com"}},
			{"ref": "slow", "name": "Slow", "type": "http", "config": {"url": "https://example.com", "basic_auth": {"username": "u", "password": {"secret": true}}}, "interval_seconds": 5, "agents": ["nowhere"], "master": false}
		],
		"status_pages": [{"ref": "Not a slug!", "title": "Page", "groups": [{"name": "", "monitors": [{"monitor": "gone"}, {"monitor": "ok"}, {"monitor": "ok"}]}]}],
		"maintenance_windows": [{"ref": "w", "title": "W", "starts_at": "tomorrow", "master": true}]}`, false)
	invalid, ok := errors.AsType[*InvalidError](err)
	if !ok {
		t.Fatalf("import: %v, want an *InvalidError", err)
	}
	for _, path := range []string{
		"$.channels[0].type",
		"$.monitors[1].interval_seconds",
		"$.monitors[1].agents",
		"$.status_pages[0].ref",
		"$.maintenance_windows[0].starts_at",
	} {
		if invalid.Fields[path] == "" {
			t.Errorf("no problem at %s: %v", path, invalid.Fields)
		}
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM monitors`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a refused import left %d monitors (%v)", n, err)
	}

	t.Run("layout problems point into the file", func(t *testing.T) {
		_, err := e.importFile(`{"format": "statusly.config/v1",
			"monitors": [{"ref": "ok", "name": "OK", "type": "http", "config": {"url": "https://example.com"}}],
			"status_pages": [{"ref": "public", "title": "Page", "groups": [{"name": "", "monitors": [{"monitor": "gone"}, {"monitor": "ok"}, {"monitor": "ok"}]}]}]}`, false)
		invalid, ok := errors.AsType[*InvalidError](err)
		if !ok {
			t.Fatalf("import: %v", err)
		}
		if invalid.Fields["$.status_pages[0].groups[0].monitors[2].monitor"] == "" || len(invalid.Fields) != 1 {
			t.Errorf("fields: %v", invalid.Fields)
		}
	})
}

func TestRoutes(t *testing.T) {
	e := newEnv(t)
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: slog.New(slog.DiscardHandler)})
	s := New(e.d, slog.New(slog.DiscardHandler))
	s.now = func() time.Time { return time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) }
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
	e.exec(`UPDATE users SET role = 'admin' WHERE email = 'boss@example.com'`)

	if status, _, _ := member.do(http.MethodGet, "/api/admin/config/export", ""); status != http.StatusForbidden {
		t.Errorf("member export: %d, want 403", status)
	}
	if status, _, _ := member.do(http.MethodPost, "/api/admin/config/import", seedFile); status != http.StatusForbidden {
		t.Errorf("member import: %d, want 403", status)
	}

	status, body, _ := admin.do(http.MethodPost, "/api/admin/config/import/preview", `{"format": "statusly.config/v1", "monitors": [{"ref": "a", "name": "A", "type": "http", "interval_seconds": 1}]}`)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, `"$.monitors[0].interval_seconds"`) {
		t.Errorf("invalid preview: %d %s", status, body)
	}
	file := strings.ReplaceAll(seedFile, `, "agents": ["Amsterdam"]`, "")
	file = strings.ReplaceAll(file, `, "agents": ["amsterdam"]`, `, "master": true`)
	status, body, _ = admin.do(http.MethodPost, "/api/admin/config/import/preview", file)
	if status != http.StatusOK || !strings.Contains(body, `"applied":false`) {
		t.Errorf("preview: %d %s", status, body)
	}
	status, body, _ = admin.do(http.MethodPost, "/api/admin/config/import", file)
	if status != http.StatusOK || !strings.Contains(body, `"applied":true`) {
		t.Errorf("import: %d %s", status, body)
	}
	status, body, header := admin.do(http.MethodGet, "/api/admin/config/export", "")
	if status != http.StatusOK || header.Get("Content-Disposition") != `attachment; filename="statusly-config-2026-12-12.json"` ||
		!strings.Contains(body, `"ref": "website-shop"`) {
		t.Errorf("export: %d %v %s", status, header, body)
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
	_, body, _ := b.do(http.MethodGet, "/api/auth/csrf", "")
	var res map[string]any
	_ = json.Unmarshal([]byte(body), &res)
	b.csrf, _ = res["csrf_token"].(string)
	_, body, _ = b.do(http.MethodPost, "/api/auth/signup", `{"email":"`+email+`","password":"correct horse battery"}`)
	_ = json.Unmarshal([]byte(body), &res)
	tok, ok := res["csrf_token"].(string)
	if !ok {
		t.Fatalf("sign up %s: %s", email, body)
	}
	b.csrf = tok
	return b
}

func (b *browser) do(method, path, body string) (int, string, http.Header) {
	b.t.Helper()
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
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out), res.Header
}

// TestSchemaMatchesTypes keeps docs/statusly.config.v1.schema.json in step
// with the types: every object lists exactly the fields its type has, and
// requires the ones a file can't leave out.
func TestSchemaMatchesTypes(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/statusly.config.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	at := func(v any, keys ...string) map[string]any {
		for _, k := range keys {
			v = v.(map[string]any)[k]
		}
		return v.(map[string]any)
	}
	defs := at(schema, "$defs")
	group := at(defs, "statusPage", "properties", "groups", "items")

	check := func(name string, o map[string]any, v any, extra ...string) {
		t.Helper()
		if o["additionalProperties"] != false {
			t.Errorf("%s: set additionalProperties to false", name)
		}
		want := map[string]bool{}
		var required []string
		typ := reflect.TypeOf(v)
		for i := range typ.NumField() {
			f := typ.Field(i)
			tag, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			want[tag] = true
			if opts != "omitempty" && f.Type.Kind() != reflect.Pointer && f.Type.Kind() != reflect.Slice {
				required = append(required, tag)
			}
		}
		for _, e := range extra {
			want[e] = true
		}
		for p := range at(o, "properties") {
			if !want[p] {
				t.Errorf("%s: the schema has %q, the type doesn't", name, p)
			}
			delete(want, p)
		}
		for p := range want {
			t.Errorf("%s: the type has %q, the schema doesn't", name, p)
		}
		var got []string
		for _, r := range o["required"].([]any) {
			got = append(got, r.(string))
		}
		slices.Sort(got)
		slices.Sort(required)
		if !slices.Equal(got, required) {
			t.Errorf("%s: required %v, want %v", name, got, required)
		}
	}
	check("document", schema, Document{}, "$schema")
	check("monitor", at(defs, "monitor"), Monitor{})
	check("statusPage", at(defs, "statusPage"), StatusPage{})
	check("group", group, Group{})
	check("pageMonitor", at(group, "properties", "monitors", "items"), PageMonitor{})
	check("channel", at(defs, "channel"), Channel{})
	check("maintenanceWindow", at(defs, "maintenanceWindow"), MaintenanceWindow{})

	if _, err := Parse([]byte(`{"$schema": "./statusly.config.v1.schema.json", "format": "statusly.config/v1"}`)); err != nil {
		t.Errorf("a file with $schema: %v", err)
	}
}
