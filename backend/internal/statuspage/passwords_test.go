package statuspage

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
)

// visitor is a browser without a session: it keeps the cookies the public
// routes set, such as a page's access cookie.
type visitor struct {
	e      *env
	client *http.Client
}

func (e *env) visitor() *visitor {
	jar, _ := cookiejar.New(nil)
	return &visitor{e: e, client: &http.Client{Jar: jar}}
}

func (v *visitor) do(method, path string, body any) answer {
	t := v.e.t
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, v.e.srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	res, err := v.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	a := answer{status: res.StatusCode, header: res.Header}
	a.raw, _ = io.ReadAll(res.Body)
	_ = json.Unmarshal(a.raw, &a.body)
	return a
}

func (v *visitor) unlock(slug, password string) answer {
	v.e.t.Helper()
	return v.do(http.MethodPost, "/api/public/status/"+slug+"/unlock", map[string]string{"password": password})
}

// addPassword adds a password to a page and returns its id.
func (e *env) addPassword(id int64, label, password string) int64 {
	e.t.Helper()
	got := e.do(http.MethodPost, pagePath(id, "/passwords"), map[string]string{"label": label, "password": password})
	want(e.t, got, http.StatusCreated)
	var pw Password
	decode(e.t, got.body["password"], &pw)
	return pw.ID
}

func publicOf(t *testing.T, a answer) PublicPage {
	t.Helper()
	var p PublicPage
	decode(t, a.body["status_page"], &p)
	return p
}

func TestPasswordsCRUD(t *testing.T) {
	e := newEnv(t)
	p := e.create(map[string]any{"slug": "acme", "title": "Acme"})

	got := e.do(http.MethodPost, pagePath(p.ID, "/passwords"), map[string]string{"label": "  Customers ", "password": "open sesame"})
	want(t, got, http.StatusCreated)
	var made Password
	decode(t, got.body["password"], &made)
	if made.Label != "Customers" || made.Password != "open sesame" || made.LastUsedAt != nil {
		t.Errorf("created %+v", made)
	}

	// Stored encrypted, shown again in the list.
	var stored string
	if err := e.pool.QueryRow(t.Context(), `SELECT password FROM status_page_passwords WHERE id = $1`, made.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "sesame") {
		t.Errorf("stored in plain text: %q", stored)
	}
	got = e.do(http.MethodGet, pagePath(p.ID, "/passwords"), nil)
	want(t, got, http.StatusOK)
	var list []Password
	decode(t, got.body["passwords"], &list)
	if len(list) != 1 || list[0].Password != "open sesame" || list[0].Label != "Customers" {
		t.Errorf("list = %+v", list)
	}

	for _, tc := range []struct {
		label, password, field string
	}{
		{"", "long enough", "label"},
		{strings.Repeat("x", MaxPasswordLabelLength+1), "long enough", "label"},
		{"Short", "12345", "password"},
		{"Long", strings.Repeat("x", MaxPasswordLength+1), "password"},
		{"Spaces", " padded password", "password"},
		{"Again", "open sesame", "password"},
	} {
		got := e.do(http.MethodPost, pagePath(p.ID, "/passwords"), map[string]string{"label": tc.label, "password": tc.password})
		want(t, got, http.StatusUnprocessableEntity)
		if fields(got)[tc.field] == nil {
			t.Errorf("%q/%q: fields %v, want %s", tc.label, tc.password, fields(got), tc.field)
		}
	}

	// A password belongs to its page.
	other := e.create(map[string]any{"slug": "other", "title": "Other"})
	want(t, e.do(http.MethodDelete, pagePath(other.ID, "/passwords/"+strconv.FormatInt(made.ID, 10)), nil), http.StatusNotFound)
	want(t, e.do(http.MethodDelete, pagePath(p.ID, "/passwords/"+strconv.FormatInt(made.ID, 10)), nil), http.StatusNoContent)
	want(t, e.do(http.MethodDelete, pagePath(p.ID, "/passwords/"+strconv.FormatInt(made.ID, 10)), nil), http.StatusNotFound)
	want(t, e.do(http.MethodGet, pagePath(999999, "/passwords"), nil), http.StatusNotFound)
}

func TestPasswordLimit(t *testing.T) {
	e := newEnv(t)
	p := e.create(map[string]any{"slug": "acme", "title": "Acme"})
	for i := range MaxPasswords {
		e.addPassword(p.ID, "Customer", "password-"+strconv.Itoa(i))
	}
	got := e.do(http.MethodPost, pagePath(p.ID, "/passwords"), map[string]string{"label": "One more", "password": "one more password"})
	want(t, got, http.StatusConflict)
	if got.body["code"] != "too_many_passwords" {
		t.Errorf("code = %v", got.body["code"])
	}
}

func TestProtectedPage(t *testing.T) {
	e := newEnv(t)
	mon := e.secretMonitor("Secret API", "up")
	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "published": true, "custom_css": ".sl-page { color: red; }"})
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), map[string]any{
		"groups": []map[string]any{{"name": "", "monitors": []map[string]any{{"monitor_id": mon}}}},
	}), http.StatusOK)
	want(t, e.do(http.MethodPut, pagePath(p.ID, "/logo"), pngImage(t)), http.StatusOK)

	got := e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"password_protected": true})
	want(t, got, http.StatusOK)
	if !pageOf(t, got).PasswordProtected {
		t.Fatal("password_protected not saved")
	}
	first := e.addPassword(p.ID, "Customers", "open sesame")
	e.addPassword(p.ID, "Partners", "partner pass")

	v := e.visitor()
	// Without access: only what the prompt shows.
	got = v.do(http.MethodGet, "/api/public/status/acme", nil)
	want(t, got, http.StatusUnauthorized)
	if got.body["code"] != "password_required" || got.header.Get("Cache-Control") != "no-store" {
		t.Errorf("locked answer: %s, Cache-Control %q", got.raw, got.header.Get("Cache-Control"))
	}
	var locked map[string]any
	decode(t, got.body["status_page"], &locked)
	if locked["title"] != "Acme" || locked["logo_url"] == nil {
		t.Errorf("locked page = %v", locked)
	}
	if strings.Contains(string(got.raw), "Secret API") || strings.Contains(string(got.raw), "groups") {
		t.Errorf("locked answer shows the page: %s", got.raw)
	}
	want(t, v.do(http.MethodGet, "/api/public/status/acme/history", nil), http.StatusUnauthorized)
	want(t, v.do(http.MethodGet, "/api/public/status/acme/custom.css", nil), http.StatusUnauthorized)
	// The web app's check that the page is there, and the prompt's logo.
	want(t, v.do(http.MethodHead, "/api/public/status/acme", nil), http.StatusOK)
	want(t, v.do(http.MethodGet, "/api/public/status/acme/logo", nil), http.StatusOK)

	got = v.unlock("acme", "open sesame!")
	want(t, got, http.StatusUnprocessableEntity)
	if got.body["code"] != "wrong_password" || fields(got)["password"] == nil {
		t.Errorf("wrong password: %s", got.raw)
	}
	want(t, v.unlock("acme", ""), http.StatusUnprocessableEntity)
	want(t, v.unlock("nope", "open sesame"), http.StatusNotFound)

	got = v.unlock("acme", "open sesame")
	want(t, got, http.StatusNoContent)
	cookie := got.header.Get("Set-Cookie")
	for _, part := range []string{AccessCookiePrefix + strconv.FormatInt(p.ID, 10) + "=", "HttpOnly", "Path=/", "SameSite=Lax", "Max-Age=2592000"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("Set-Cookie %q lacks %q", cookie, part)
		}
	}
	got = v.do(http.MethodGet, "/api/public/status/acme", nil)
	want(t, got, http.StatusOK)
	if got.header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("Cache-Control = %q", got.header.Get("Cache-Control"))
	}
	page := publicOf(t, got)
	if !page.Noindex || len(page.Groups) != 1 {
		t.Errorf("unlocked page = %+v", page)
	}
	want(t, v.do(http.MethodGet, "/api/public/status/acme/history", nil), http.StatusOK)
	got = v.do(http.MethodGet, "/api/public/status/acme/custom.css", nil)
	want(t, got, http.StatusOK)
	if got.header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("custom.css Cache-Control = %q", got.header.Get("Cache-Control"))
	}

	// The use is recorded.
	got = e.do(http.MethodGet, pagePath(p.ID, "/passwords"), nil)
	var list []Password
	decode(t, got.body["passwords"], &list)
	if list[0].LastUsedAt == nil || list[1].LastUsedAt != nil {
		t.Errorf("last used: %v, %v", list[0].LastUsedAt, list[1].LastUsedAt)
	}

	// Another visitor's access doesn't carry over; deleting the password
	// ends this one's.
	want(t, e.visitor().do(http.MethodGet, "/api/public/status/acme", nil), http.StatusUnauthorized)
	want(t, e.do(http.MethodDelete, pagePath(p.ID, "/passwords/"+strconv.FormatInt(first, 10)), nil), http.StatusNoContent)
	want(t, v.do(http.MethodGet, "/api/public/status/acme", nil), http.StatusUnauthorized)
	want(t, v.unlock("acme", "partner pass"), http.StatusNoContent)
	want(t, v.do(http.MethodGet, "/api/public/status/acme", nil), http.StatusOK)

	// Without protection, anyone reads it again, from a shared cache too.
	want(t, e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"password_protected": false}), http.StatusOK)
	got = e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	if got.header.Get("Cache-Control") != publicCacheControl || publicOf(t, got).Noindex {
		t.Errorf("open page: Cache-Control %q, noindex %v", got.header.Get("Cache-Control"), publicOf(t, got).Noindex)
	}
	// An unlock of an open page needs no password and sets no cookie.
	got = e.visitor().unlock("acme", "anything")
	want(t, got, http.StatusNoContent)
	if got.header.Get("Set-Cookie") != "" {
		t.Errorf("Set-Cookie on an open page: %q", got.header.Get("Set-Cookie"))
	}
}

// A protected page without passwords opens for nobody: deleting the last
// password never makes it public.
func TestProtectedPageWithoutPasswords(t *testing.T) {
	e := newEnv(t)
	e.create(map[string]any{"slug": "acme", "title": "Acme", "published": true, "password_protected": true})
	v := e.visitor()
	want(t, v.unlock("acme", "anything"), http.StatusUnprocessableEntity)
	want(t, v.do(http.MethodGet, "/api/public/status/acme", nil), http.StatusUnauthorized)
}

// One page's access cookie doesn't open another page, and a forged or
// expired one opens none.
func TestAccessCookieScope(t *testing.T) {
	e := newEnv(t)
	a := e.create(map[string]any{"slug": "a", "title": "A", "published": true, "password_protected": true})
	b := e.create(map[string]any{"slug": "b", "title": "B", "published": true, "password_protected": true})
	e.addPassword(a.ID, "A", "password a")
	e.addPassword(b.ID, "B", "password b")

	v := e.visitor()
	got := v.unlock("a", "password a")
	want(t, got, http.StatusNoContent)
	var value string
	for _, c := range got.header.Values("Set-Cookie") {
		if name, rest, ok := strings.Cut(c, "="); ok && name == e.svc.accessCookieName(a.ID) {
			value, _, _ = strings.Cut(rest, ";")
		}
	}
	if value == "" {
		t.Fatal("no access cookie")
	}
	request := func(slug, name, value string) int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, e.srv.URL+"/api/public/status/"+slug, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: name, Value: value})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if got := request("a", e.svc.accessCookieName(a.ID), value); got != http.StatusOK {
		t.Errorf("page a with its cookie: %d", got)
	}
	if got := request("b", e.svc.accessCookieName(b.ID), value); got != http.StatusUnauthorized {
		t.Errorf("page b with page a's cookie: %d", got)
	}
	if got := request("a", e.svc.accessCookieName(a.ID), value+"x"); got != http.StatusUnauthorized {
		t.Errorf("page a with a forged cookie: %d", got)
	}

	// Past accessTTL the cookie no longer counts.
	e.svc.now = func() time.Time { return time.Now().Add(accessTTL + time.Hour) }
	if got := request("a", e.svc.accessCookieName(a.ID), value); got != http.StatusUnauthorized {
		t.Errorf("page a with an expired cookie: %d", got)
	}
}

func TestUnlockRateLimit(t *testing.T) {
	e := newEnv(t)
	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "published": true, "password_protected": true})
	e.addPassword(p.ID, "Customers", "open sesame")
	e.svc.unlockByIP = ratelimit.New(time.Hour, 2)
	v := e.visitor()
	want(t, v.unlock("acme", "guess one"), http.StatusUnprocessableEntity)
	want(t, v.unlock("acme", "guess two"), http.StatusUnprocessableEntity)
	got := v.unlock("acme", "open sesame")
	want(t, got, http.StatusTooManyRequests)
	if got.body["code"] != "too_many_attempts" || got.header.Get("Retry-After") == "" {
		t.Errorf("throttled: %s, Retry-After %q", got.raw, got.header.Get("Retry-After"))
	}
}
