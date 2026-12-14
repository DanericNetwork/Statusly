package statuspage

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// env is the status page routes and the auth routes on a fresh database,
// with a signed-in browser.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *httptest.Server
	client *http.Client
	csrf   string
	svc    *Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	s := New(e.pool, box, discard)
	e.svc = s
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), s.Routes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	jar, _ := cookiejar.New(nil)
	e.client = &http.Client{Jar: jar}

	got := e.do(http.MethodGet, "/api/auth/csrf", nil)
	want(t, got, http.StatusOK)
	e.csrf = got.body["csrf_token"].(string)
	got = e.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": "ada@example.com", "password": "correct horse battery"})
	want(t, got, http.StatusCreated)
	e.csrf = got.body["csrf_token"].(string)
	return e
}

type answer struct {
	status int
	header http.Header
	raw    []byte
	body   map[string]any
}

// do sends a request with e's cookies and CSRF token. A []byte body is
// sent as is, anything else as JSON.
func (e *env) do(method, path string, body any) answer {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if e.csrf != "" {
		req.Header.Set(auth.CSRFHeader, e.csrf)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	a := answer{status: res.StatusCode, header: res.Header}
	a.raw, _ = io.ReadAll(res.Body)
	_ = json.Unmarshal(a.raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %s", a.status, status, a.raw)
	}
}

// decode turns an answer's value into v.
func decode(t *testing.T, value any, v any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func pageOf(t *testing.T, a answer) Page {
	t.Helper()
	var p Page
	decode(t, a.body["status_page"], &p)
	return p
}

func groupsOf(t *testing.T, a answer) []Group {
	t.Helper()
	var g []Group
	decode(t, a.body["groups"], &g)
	return g
}

// fields returns the field errors of an answer.
func fields(a answer) map[string]any {
	f, _ := a.body["fields"].(map[string]any)
	return f
}

func (e *env) create(body map[string]any) Page {
	e.t.Helper()
	got := e.do(http.MethodPost, "/api/status-pages", body)
	want(e.t, got, http.StatusCreated)
	return pageOf(e.t, got)
}

// monitor stores a monitor straight in the database and returns its id.
func (e *env) monitor(name string) int64 {
	e.t.Helper()
	row, err := store.New(e.pool).CreateMonitor(e.t.Context(), store.CreateMonitorParams{
		Name: name, Type: "http", Config: []byte(`{}`), IntervalSeconds: 60, TimeoutSeconds: 10,
		Tags: []string{}, Confirmation: "quorum", Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return row.ID
}

func pagePath(id int64, rest string) string {
	return "/api/status-pages/" + strconv.FormatInt(id, 10) + rest
}

func TestCRUD(t *testing.T) {
	e := newEnv(t)

	p := e.create(map[string]any{"slug": " Acme-Status ", "title": " Acme "})
	if p.Slug != "acme-status" || p.Title != "Acme" {
		t.Errorf("slug %q, title %q: want them trimmed, the slug in lower case", p.Slug, p.Title)
	}
	// The defaults: not public yet, uptime shown, response times hidden.
	if p.Style != StyleBars || p.Theme != "auto" || !p.ShowUptime || p.ShowResponseTimes ||
		p.HistoryDays != 90 || p.Published || p.Noindex || p.AccentColor != nil || p.Logo != nil || p.Favicon != nil {
		t.Errorf("defaults: %+v", p)
	}

	got := e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{
		"style": "cards", "accent_color": "#16A34A", "theme": "dark", "history_days": 30,
		"show_response_times": true, "published": true, "footer_html": "Run by <strong>Acme</strong>",
	})
	want(t, got, http.StatusOK)
	up := pageOf(t, got)
	if up.Style != StyleCards || up.AccentColor == nil || *up.AccentColor != "#16a34a" || up.Theme != "dark" ||
		up.HistoryDays != 30 || !up.ShowResponseTimes || !up.Published || up.FooterHTML != "Run by <strong>Acme</strong>" {
		t.Errorf("after PATCH: %+v", up)
	}
	if up.Slug != "acme-status" || up.Title != "Acme" || !up.ShowUptime {
		t.Errorf("PATCH changed fields it wasn't sent: %+v", up)
	}

	// An empty accent colour goes back to the theme's.
	got = e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"accent_color": ""})
	want(t, got, http.StatusOK)
	if c := pageOf(t, got).AccentColor; c != nil {
		t.Errorf("accent_color %q, want null", *c)
	}

	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{}), http.StatusBadRequest)

	e.create(map[string]any{"slug": "beta", "title": "Beta"})
	got = e.do(http.MethodGet, "/api/status-pages", nil)
	want(t, got, http.StatusOK)
	var list []Page
	decode(t, got.body["status_pages"], &list)
	if len(list) != 2 || list[0].Title != "Acme" || list[1].Title != "Beta" {
		t.Errorf("list: %+v", list)
	}

	got = e.do(http.MethodGet, pagePath(p.ID, ""), nil)
	want(t, got, http.StatusOK)
	if g := groupsOf(t, got); len(g) != 0 {
		t.Errorf("a new page has groups: %+v", g)
	}

	want(t, e.do(http.MethodDelete, pagePath(p.ID, ""), nil), http.StatusNoContent)
	want(t, e.do(http.MethodGet, pagePath(p.ID, ""), nil), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, pagePath(p.ID, ""), nil), http.StatusNotFound)
	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"title": "Gone"}), http.StatusNotFound)
	want(t, e.do(http.MethodGet, "/api/status-pages/nope", nil), http.StatusNotFound)
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	tests := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"no slug", map[string]any{"title": "A"}, "slug"},
		{"slug with a space", map[string]any{"slug": "my page", "title": "A"}, "slug"},
		{"slug with an underscore", map[string]any{"slug": "my_page", "title": "A"}, "slug"},
		{"slug starting with a hyphen", map[string]any{"slug": "-page", "title": "A"}, "slug"},
		{"slug ending with a hyphen", map[string]any{"slug": "page-", "title": "A"}, "slug"},
		{"slug too long", map[string]any{"slug": strings.Repeat("a", MaxSlugLength+1), "title": "A"}, "slug"},
		{"reserved slug", map[string]any{"slug": "admin", "title": "A"}, "slug"},
		{"reserved slug in capitals", map[string]any{"slug": "API", "title": "A"}, "slug"},
		{"no title", map[string]any{"slug": "a", "title": "  "}, "title"},
		{"title too long", map[string]any{"slug": "a", "title": strings.Repeat("é", MaxTitleLength+1)}, "title"},
		{"description too long", map[string]any{"slug": "a", "title": "A", "description": strings.Repeat("x", MaxDescriptionLength+1)}, "description"},
		{"header too long", map[string]any{"slug": "a", "title": "A", "header_html": strings.Repeat("x", MaxCustomHTMLBytes+1)}, "header_html"},
		{"footer too long", map[string]any{"slug": "a", "title": "A", "footer_html": strings.Repeat("x", MaxCustomHTMLBytes+1)}, "footer_html"},
		{"footer too long once escaped", map[string]any{"slug": "a", "title": "A", "footer_html": strings.Repeat("&", MaxCustomHTMLBytes/2)}, "footer_html"},
		{"unknown style", map[string]any{"slug": "a", "title": "A", "style": "grid"}, "style"},
		{"short accent colour", map[string]any{"slug": "a", "title": "A", "accent_color": "#abc"}, "accent_color"},
		{"named accent colour", map[string]any{"slug": "a", "title": "A", "accent_color": "red"}, "accent_color"},
		{"unknown theme", map[string]any{"slug": "a", "title": "A", "theme": "system"}, "theme"},
		{"other history length", map[string]any{"slug": "a", "title": "A", "history_days": 45}, "history_days"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPost, "/api/status-pages", tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if _, ok := fields(got)[tt.field]; !ok || len(fields(got)) != 1 {
				t.Errorf("fields %v, want only %q", fields(got), tt.field)
			}
		})
	}

	// Every style in Styles is accepted, so adding one needs no other change.
	for _, style := range Styles {
		e.create(map[string]any{"slug": "style-" + string(style), "title": "A", "style": style})
	}
}

func TestSlugConflict(t *testing.T) {
	e := newEnv(t)
	a := e.create(map[string]any{"slug": "acme", "title": "Acme"})
	b := e.create(map[string]any{"slug": "beta", "title": "Beta"})

	got := e.do(http.MethodPost, "/api/status-pages", map[string]any{"slug": "ACME", "title": "Other"})
	want(t, got, http.StatusUnprocessableEntity)
	if _, ok := fields(got)["slug"]; !ok {
		t.Errorf("create: fields %v, want slug", fields(got))
	}

	got = e.do(http.MethodPatch, pagePath(b.ID, ""), map[string]any{"slug": "acme"})
	want(t, got, http.StatusUnprocessableEntity)
	if _, ok := fields(got)["slug"]; !ok {
		t.Errorf("update: fields %v, want slug", fields(got))
	}

	// A page keeps its own slug on a save, and a freed slug can be taken.
	want(t, e.do(http.MethodPatch, pagePath(a.ID, ""), map[string]any{"slug": "acme", "title": "Acme 2"}), http.StatusOK)
	want(t, e.do(http.MethodDelete, pagePath(a.ID, ""), nil), http.StatusNoContent)
	want(t, e.do(http.MethodPatch, pagePath(b.ID, ""), map[string]any{"slug": "acme"}), http.StatusOK)
}

// layoutBody builds a PUT layout body: each group is a name and monitors.
func layoutBody(groups ...map[string]any) map[string]any {
	if groups == nil {
		groups = []map[string]any{}
	}
	return map[string]any{"groups": groups}
}

func group(name string, monitors ...map[string]any) map[string]any {
	if monitors == nil {
		monitors = []map[string]any{}
	}
	return map[string]any{"name": name, "monitors": monitors}
}

func mon(id int64, displayName ...string) map[string]any {
	m := map[string]any{"monitor_id": id}
	if len(displayName) > 0 {
		m["display_name"] = displayName[0]
	}
	return m
}

// summary writes a layout as "Group: monitor, monitor | Group: ...", with
// a display name after an equals sign.
func summary(groups []Group) string {
	parts := make([]string, len(groups))
	for i, g := range groups {
		names := make([]string, len(g.Monitors))
		for j, m := range g.Monitors {
			names[j] = m.MonitorName
			if m.DisplayName != nil {
				names[j] += "=" + *m.DisplayName
			}
		}
		parts[i] = g.Name + ": " + strings.Join(names, ", ")
	}
	return strings.Join(parts, " | ")
}

func TestLayout(t *testing.T) {
	e := newEnv(t)
	p := e.create(map[string]any{"slug": "acme", "title": "Acme"})
	api, web, db := e.monitor("api"), e.monitor("web"), e.monitor("db")
	path := pagePath(p.ID, "/layout")

	got := e.do(http.MethodPut, path, layoutBody(
		group(" Public ", mon(web, " Website "), mon(api)),
		group("Internal", mon(db, "")),
		group(""),
	))
	want(t, got, http.StatusOK)
	const first = "Public: web=Website, api | Internal: db | : "
	if s := summary(groupsOf(t, got)); s != first {
		t.Errorf("PUT answered %q, want %q", s, first)
	}
	got = e.do(http.MethodGet, pagePath(p.ID, ""), nil)
	want(t, got, http.StatusOK)
	if s := summary(groupsOf(t, got)); s != first {
		t.Errorf("GET answered %q, want %q", s, first)
	}
	if !pageOf(t, got).UpdatedAt.After(p.UpdatedAt) {
		t.Error("saving the layout didn't move updated_at")
	}

	// A new layout replaces the old one, order included.
	got = e.do(http.MethodPut, path, layoutBody(group("All", mon(db), mon(api))))
	want(t, got, http.StatusOK)
	if s := summary(groupsOf(t, got)); s != "All: db, api" {
		t.Errorf("after replace: %q", s)
	}

	// A refused layout leaves the stored one as it was.
	refused := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"unknown monitor", layoutBody(group("A", mon(api), mon(999999))), "groups.0.monitors.1.monitor_id"},
		{"monitor twice", layoutBody(group("A", mon(api)), group("B", mon(web), mon(api))), "groups.1.monitors.1.monitor_id"},
		{"no monitor id", layoutBody(group("A", map[string]any{"display_name": "X"})), "groups.0.monitors.0.monitor_id"},
		{"long group name", layoutBody(group(strings.Repeat("x", MaxGroupNameLength+1))), "groups.0.name"},
		{"long display name", layoutBody(group("A", mon(api, strings.Repeat("x", MaxDisplayName+1)))), "groups.0.monitors.0.display_name"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			got := e.do(http.MethodPut, path, tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			if _, ok := fields(got)[tt.field]; !ok {
				t.Errorf("fields %v, want %q", fields(got), tt.field)
			}
		})
	}
	got = e.do(http.MethodGet, pagePath(p.ID, ""), nil)
	if s := summary(groupsOf(t, got)); s != "All: db, api" {
		t.Errorf("after refused layouts: %q", s)
	}

	tooMany := make([]map[string]any, MaxGroups+1)
	for i := range tooMany {
		tooMany[i] = group("G")
	}
	got = e.do(http.MethodPut, path, layoutBody(tooMany...))
	want(t, got, http.StatusUnprocessableEntity)
	if _, ok := fields(got)["groups"]; !ok {
		t.Errorf("too many groups: fields %v", fields(got))
	}

	// A monitor may be on several pages.
	other := e.create(map[string]any{"slug": "other", "title": "Other"})
	want(t, e.do(http.MethodPut, pagePath(other.ID, "/layout"), layoutBody(group("A", mon(api)))), http.StatusOK)

	want(t, e.do(http.MethodPut, path, map[string]any{}), http.StatusBadRequest)
	want(t, e.do(http.MethodPut, pagePath(999999, "/layout"), layoutBody()), http.StatusNotFound)

	// An empty list clears the layout.
	got = e.do(http.MethodPut, path, layoutBody())
	want(t, got, http.StatusOK)
	if g := groupsOf(t, got); len(g) != 0 {
		t.Errorf("after clearing: %+v", g)
	}
}

func TestDeletingAMonitorRemovesItFromEveryPage(t *testing.T) {
	e := newEnv(t)
	api, web := e.monitor("api"), e.monitor("web")
	var pages []Page
	for _, slug := range []string{"one", "two"} {
		p := e.create(map[string]any{"slug": slug, "title": slug})
		want(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(group("G", mon(api), mon(web)))), http.StatusOK)
		pages = append(pages, p)
	}

	n, err := store.New(e.pool).DeleteMonitor(t.Context(), api)
	if err != nil || n != 1 {
		t.Fatalf("delete monitor: %d, %v", n, err)
	}
	for _, p := range pages {
		got := e.do(http.MethodGet, pagePath(p.ID, ""), nil)
		want(t, got, http.StatusOK)
		if s := summary(groupsOf(t, got)); s != "G: web" {
			t.Errorf("page %s: %q, want the group without api", p.Slug, s)
		}
	}
}

func pngImage(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const svgImage = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`

func TestImages(t *testing.T) {
	e := newEnv(t)
	p := e.create(map[string]any{"slug": "acme", "title": "Acme"})
	logo := pngImage(t)

	got := e.do(http.MethodPut, pagePath(p.ID, "/logo"), logo)
	want(t, got, http.StatusOK)
	withLogo := pageOf(t, got)
	if withLogo.Logo == nil || withLogo.Logo.ContentType != typePNG || withLogo.Logo.Size != len(logo) || withLogo.Favicon != nil {
		t.Fatalf("after upload: logo %+v, favicon %+v", withLogo.Logo, withLogo.Favicon)
	}
	got = e.do(http.MethodGet, withLogo.Logo.URL, nil)
	want(t, got, http.StatusOK)
	if !bytes.Equal(got.raw, logo) || got.header.Get("Content-Type") != typePNG || got.header.Get("Content-Security-Policy") != imageCSP {
		t.Errorf("served logo: %d bytes, headers %v", len(got.raw), got.header)
	}

	// An SVG replaces the PNG; a WebP favicon sits next to it.
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/logo"), []byte(svgImage)), http.StatusOK)
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 16)...)
	got = e.do(http.MethodPut, pagePath(p.ID, "/favicon"), webp)
	want(t, got, http.StatusOK)
	both := pageOf(t, got)
	if both.Logo == nil || both.Logo.ContentType != typeSVG || both.Favicon == nil || both.Favicon.ContentType != typeWebP {
		t.Fatalf("logo %+v, favicon %+v", both.Logo, both.Favicon)
	}
	got = e.do(http.MethodGet, pagePath(p.ID, "/logo"), nil)
	if string(got.raw) != svgImage || got.header.Get("Content-Type") != typeSVG {
		t.Errorf("served SVG logo: %q, %v", got.raw, got.header)
	}

	// Refused uploads keep the stored image.
	for name, body := range map[string][]byte{
		"empty":     {},
		"text":      []byte("hello"),
		"jpeg":      {0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F'},
		"script":    []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"too large": append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, MaxImageSize)...),
	} {
		t.Run(name, func(t *testing.T) {
			got := e.do(http.MethodPut, pagePath(p.ID, "/logo"), body)
			want(t, got, http.StatusUnprocessableEntity)
			if _, ok := fields(got)["logo"]; !ok {
				t.Errorf("fields %v, want logo", fields(got))
			}
		})
	}
	got = e.do(http.MethodGet, pagePath(p.ID, "/logo"), nil)
	if string(got.raw) != svgImage {
		t.Errorf("after refused uploads the logo is %q", got.raw)
	}

	got = e.do(http.MethodDelete, pagePath(p.ID, "/logo"), nil)
	want(t, got, http.StatusOK)
	if after := pageOf(t, got); after.Logo != nil || after.Favicon == nil {
		t.Errorf("after delete: logo %+v, favicon %+v", after.Logo, after.Favicon)
	}
	want(t, e.do(http.MethodGet, pagePath(p.ID, "/logo"), nil), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, pagePath(p.ID, "/logo"), nil), http.StatusOK)
	want(t, e.do(http.MethodPut, pagePath(999999, "/logo"), logo), http.StatusNotFound)
	want(t, e.do(http.MethodGet, pagePath(999999, "/favicon"), nil), http.StatusNotFound)

	// Deleting the page deletes its images.
	want(t, e.do(http.MethodDelete, pagePath(p.ID, ""), nil), http.StatusNoContent)
	var n int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM status_page_images").Scan(&n); err != nil || n != 0 {
		t.Errorf("images left after deleting the page: %d, %v", n, err)
	}
}

func TestImageType(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{"svg", svgImage, typeSVG},
		{"svg with doctype", `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg xmlns="http://www.w3.org/2000/svg"/>`, typeSVG},
		{"svg with a link", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><a xlink:href="https://example.com"><rect/></a></svg>`, typeSVG},
		{"html", `<html><body>hi</body></html>`, ""},
		{"svg not at the root", `<g><svg xmlns="http://www.w3.org/2000/svg"/></g>`, ""},
		{"broken xml", `<svg xmlns="http://www.w3.org/2000/svg"><rect></svg>`, ""},
		{"script", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`, ""},
		{"event handler", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`, ""},
		{"event handler in capitals", `<svg xmlns="http://www.w3.org/2000/svg"><rect ONCLICK="alert(1)"/></svg>`, ""},
		{"javascript link", `<svg xmlns="http://www.w3.org/2000/svg"><a href=" java script:alert(1)"><rect/></a></svg>`, ""},
		{"foreign object", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div/></foreignObject></svg>`, ""},
		{"damaged png", "\x89PNG\r\n\x1a\nnot really", ""},
		{"gif", "GIF89a\x01\x00\x01\x00", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, problem := imageType([]byte(tt.data))
			if got != tt.want || (got == "") == (problem == "") {
				t.Errorf("imageType = %q, %q; want %q", got, problem, tt.want)
			}
		})
	}
}
