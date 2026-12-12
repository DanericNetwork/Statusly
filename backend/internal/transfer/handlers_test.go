package transfer

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

type handlerEnv struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	csrf   string
}

// signIn signs up an account, a member, in a new browser and returns it.
func (e *handlerEnv) signIn(email string) *handlerEnv {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &handlerEnv{t: e.t, srv: e.srv, client: &http.Client{Jar: jar}}
	res := b.json(http.MethodGet, "/api/auth/csrf", "")
	b.csrf, _ = res["csrf_token"].(string)
	res = b.json(http.MethodPost, "/api/auth/signup", `{"email":"`+email+`","password":"correct horse battery"}`)
	tok, ok := res["csrf_token"].(string)
	if !ok {
		e.t.Fatalf("sign up %s: %v", email, res)
	}
	b.csrf = tok
	return b
}

func (e *handlerEnv) json(method, path, body string) map[string]any {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if e.csrf != "" {
		req.Header.Set(auth.CSRFHeader, e.csrf)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out
}

// post sends the export form the way a browser's plain form post does.
func (e *handlerEnv) post(form url.Values) (answer, []byte) {
	e.t.Helper()
	req, _ := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.srv.URL+"/api/admin/transfer/export",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return answer{StatusCode: res.StatusCode, Header: res.Header}, body
}

// answer is the part of a response the tests look at.
type answer struct {
	StatusCode int
	Header     http.Header
}

func TestExportRoute(t *testing.T) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool := dbtest.EmptyDB(t)
	box := newBox(t)
	a := auth.New(pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	s := New(pool, source(box, nil), func() string { return "https://status.example.com" }, discard)
	mux := http.NewServeMux()
	for _, routes := range []map[string]http.Handler{a.Routes(), s.AdminRoutes(a)} {
		for pattern, h := range routes {
			mux.Handle(pattern, h)
		}
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	e := &handlerEnv{t: t, srv: srv}
	admin := e.signIn("boss@example.com")
	member := e.signIn("member@example.com")
	exec(t, pool, `UPDATE users SET role = 'admin' WHERE email = 'boss@example.com'`)
	seed(t, pool, box)

	t.Run("members get 403", func(t *testing.T) {
		res, _ := member.post(url.Values{"passphrase": {testPassphrase}, "csrf_token": {member.csrf}})
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", res.StatusCode)
		}
	})
	t.Run("without the CSRF token", func(t *testing.T) {
		res, _ := admin.post(url.Values{"passphrase": {testPassphrase}})
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", res.StatusCode)
		}
	})
	t.Run("short passphrase", func(t *testing.T) {
		res, body := admin.post(url.Values{"passphrase": {"short"}, "csrf_token": {admin.csrf}})
		if res.StatusCode != http.StatusUnprocessableEntity || !bytes.Contains(body, []byte("passphrase")) {
			t.Errorf("status %d, body %s; want 422 about the passphrase", res.StatusCode, body)
		}
	})
	t.Run("download", func(t *testing.T) {
		res, body := admin.post(url.Values{"passphrase": {testPassphrase}, "history": {"on"}, "csrf_token": {admin.csrf}})
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d, body %s", res.StatusCode, body)
		}
		cd := res.Header.Get("Content-Disposition")
		if !strings.HasPrefix(cd, `attachment; filename="statusly-status.example.com-`) || !strings.HasSuffix(cd, `.statusly"`) {
			t.Errorf("Content-Disposition = %q", cd)
		}
		o := open(t, body, testPassphrase)
		if !o.manifest.History {
			t.Error("history was asked for")
		}
		if users := o.table(t, "users"); len(users) != 4 {
			t.Errorf("users has %d lines, want a header and 3 rows", len(users))
		}
	})
	t.Run("without history", func(t *testing.T) {
		_, body := admin.post(url.Values{"passphrase": {testPassphrase}, "csrf_token": {admin.csrf}})
		if open(t, body, testPassphrase).manifest.History {
			t.Error("history was left out")
		}
		if open(t, body, testPassphrase).manifest.Final {
			t.Error("an export outside move mode is not final")
		}
	})
	t.Run("in move mode the export is final", func(t *testing.T) {
		exec(t, pool, `UPDATE instance SET moving_since = now()`)
		res, body := admin.post(url.Values{"passphrase": {testPassphrase}, "csrf_token": {admin.csrf}})
		exec(t, pool, `UPDATE instance SET moving_since = NULL`)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d, body %s", res.StatusCode, body)
		}
		if !open(t, body, testPassphrase).manifest.Final {
			t.Error("manifest.final = false, want true")
		}
	})
}

func TestFileName(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 30, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"https://status.example.com/": "statusly-status.example.com-20261212-1030.statusly",
		"":                            "statusly-20261212-1030.statusly",
		"http://[::1]:8080":           "statusly-1-20261212-1030.statusly",
	} {
		if got := fileName(in, now); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}
