package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/check/dockercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/pushcheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/servercheck"
	"github.com/DanericNetwork/statusly/backend/internal/check/tcpcheck"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/maintenance"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webhook"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
)

// env is the agent routes, the monitor routes and the auth routes on a
// fresh database, with a fixed clock that tests move.
type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	s    *Service
	srv  *httptest.Server
	now  time.Time
}

// testSMTP is the site's mail server in these tests.
var testSMTP = smtpmail.Settings{Host: "smtp.example.com", Port: 465, Password: "smtp-password", From: "status@example.com"}

func newEnv(t *testing.T) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, pool: dbtest.EmptyDB(t), now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	a := auth.New(e.pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	checks := check.NewRegistry()
	checks.Register(httpcheck.Type, httpcheck.New("test"))
	checks.Register(tcpcheck.Type, tcpcheck.New())
	checks.Register(pushcheck.Type, pushcheck.New())
	docker, err := dockercheck.New("")
	if err != nil {
		t.Fatal(err)
	}
	checks.Register(dockercheck.Type, docker)
	checks.Register(servercheck.Type, servercheck.New("", ""))
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	publicURL := func() string { return "https://status.example.com/" }
	monitors := monitor.New(e.pool, checks, box, publicURL, discard)
	notifiers := notify.NewRegistry()
	notifiers.Register(webhook.Type, webhook.New("test"))
	notifiers.Register(email.Type, email.New(testSMTP, func() string { return "UTC" }))
	channels := notification.New(e.pool, notifiers, box, notification.Config{
		SiteName: func() string { return "Statusly" }, Language: func() string { return "en" }, PublicURL: publicURL, Logger: discard,
	})
	windows := maintenance.New(e.pool, maintenance.Config{TimeZone: func() string { return "UTC" }, Logger: discard})
	e.s = New(e.pool, Config{
		PublicURL: publicURL, Monitors: monitors, Maintenance: windows, Logger: discard, Identity: testIdentity,
		LocalAlerts: LocalAlertSources{
			Channels: channels,
			Site:     func() agentapi.Site { return agentapi.Site{Name: "Statusly", Language: "en", TimeZone: "UTC"} },
			SMTP: func() agentapi.SMTP {
				return agentapi.SMTP{Host: testSMTP.Host, Port: testSMTP.Port, Password: testSMTP.Password, From: testSMTP.From, Security: "tls"}
			},
			WebPush: func() agentapi.WebPush { return agentapi.WebPush{} },
			PushSubscriptions: func(context.Context, []int64) ([]webpush.Subscription, error) {
				return nil, nil
			},
		},
	})
	e.s.now = func() time.Time { return e.now }
	routes := a.Routes()
	maps.Copy(routes, e.s.AdminRoutes(a))
	maps.Copy(routes, e.s.UserRoutes(a))
	maps.Copy(routes, e.s.Routes())
	maps.Copy(routes, monitors.Routes(a))
	maps.Copy(routes, channels.Routes(a))
	maps.Copy(routes, windows.Routes(a))
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.Handle(pattern, h)
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

// browser is a signed-in user.
type browser struct {
	e      *env
	client *http.Client
	csrf   string
}

type answer struct {
	status int
	raw    string
	body   map[string]any
	header http.Header
}

// signUp makes an account with the role given and signs it in.
func (e *env) signUp(email, role string) *browser {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{e: e, client: &http.Client{Jar: jar}}
	got := b.do(http.MethodGet, "/api/auth/csrf", nil)
	b.csrf = got.body["csrf_token"].(string)
	got = b.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": email, "password": "correct horse battery"})
	want(e.t, got, http.StatusCreated)
	b.csrf = got.body["csrf_token"].(string)
	id := got.body["user"].(map[string]any)["id"]
	if _, err := e.pool.Exec(e.t.Context(), "UPDATE users SET role = $1 WHERE id = $2", role, id); err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (b *browser) do(method, path string, body any) answer {
	return b.e.send(b.client, method, path, body, map[string]string{auth.CSRFHeader: b.csrf})
}

// agent calls an agent route with token as the bearer token, from ip.
func (e *env) agent(method, path, token, ip string, body any) answer {
	h := map[string]string{"X-Forwarded-For": ip}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	return e.send(http.DefaultClient, method, path, body, h)
}

func (e *env) send(client *http.Client, method, path string, body any, header map[string]string) answer {
	e.t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if host, ok := header["Host"]; ok {
		req.Host = host // Go sends req.Host, not a Host header
	}
	res, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode, raw: string(raw), header: res.Header}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %s", a.status, status, a.raw)
	}
}

func decode[T any](t *testing.T, v any) T {
	t.Helper()
	raw, _ := json.Marshal(v)
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

// create adds an agent and returns it with its enrollment.
func (b *browser) create(name string) (Agent, Enrollment) {
	b.e.t.Helper()
	got := b.do(http.MethodPost, "/api/admin/agents", map[string]string{"name": name})
	want(b.e.t, got, http.StatusCreated)
	return decode[Agent](b.e.t, got.body["agent"]), decode[Enrollment](b.e.t, got.body["enrollment"])
}

var report = map[string]string{"version": "v1.2.3", "hostname": "nas.local", "os": "linux", "arch": "arm64"}

// enroll trades token for a credential, which it returns.
func (e *env) enroll(token string) string {
	e.t.Helper()
	got := e.agent(http.MethodPost, "/api/agent/v1/enroll", token, "203.0.113.7", report)
	want(e.t, got, http.StatusOK)
	credential, _ := got.body["credential"].(string)
	if credential == "" {
		e.t.Fatalf("no credential in %s", got.raw)
	}
	return credential
}

func agentPath(id int64, suffix string) string {
	return fmt.Sprintf("/api/admin/agents/%d%s", id, suffix)
}

// An enrollment token works once, and the agent it enrolls is online with
// what it reported. Neither the token nor the credential is ever listed.
func TestEnrollmentTokenWorksOnce(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)

	a, enrollment := admin.create("  NAS  ")
	if a.Name != "NAS" || a.Status != StatusPending || a.EnrolledAt != nil {
		t.Fatalf("new agent %+v", a)
	}
	if enrollment.MasterURL != "https://status.example.com" || !enrollment.ExpiresAt.Equal(e.now.Add(EnrollmentTTL)) ||
		a.EnrollmentExpiresAt == nil || !a.EnrollmentExpiresAt.Equal(enrollment.ExpiresAt) {
		t.Fatalf("enrollment %+v, agent expiry %v", enrollment, a.EnrollmentExpiresAt)
	}

	credential := e.enroll(enrollment.Token)
	got := e.agent(http.MethodPost, "/api/agent/v1/enroll", enrollment.Token, "203.0.113.7", report)
	want(t, got, http.StatusUnauthorized)

	got = e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.8", nil)
	want(t, got, http.StatusOK)
	if me := decode[agentapi.Agent](t, got.body["agent"]); me.ID != a.ID || me.Name != "NAS" {
		t.Errorf("me %+v", me)
	}

	got = admin.do(http.MethodGet, "/api/admin/agents", nil)
	want(t, got, http.StatusOK)
	for _, secret := range []string{enrollment.Token, credential} {
		if strings.Contains(got.raw, secret) {
			t.Errorf("the list shows a secret: %s", got.raw)
		}
	}
	list := decode[[]Agent](t, got.body["agents"])
	if len(list) != 1 {
		t.Fatalf("agents %+v", list)
	}
	l := list[0]
	if l.Status != StatusOnline || l.EnrolledAt == nil || l.EnrollmentExpiresAt != nil ||
		l.Version != "v1.2.3" || l.Hostname != "nas.local" || l.OS != "linux" || l.Arch != "arm64" ||
		l.LastIP == nil || l.LastIP.String() != "203.0.113.8" {
		t.Errorf("enrolled agent %+v", l)
	}
}

// An agent reports its version in the User-Agent of every call, so an
// upgraded agent shows its new version without enrolling again. Another
// client's User-Agent leaves the version as it was.
func TestAgentCallsReportTheVersion(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	_, credential := e.enrolled(admin, "NAS")
	version := func() string {
		t.Helper()
		got := admin.do(http.MethodGet, "/api/admin/agents", nil)
		want(t, got, http.StatusOK)
		return decode[[]Agent](t, got.body["agents"])[0].Version
	}
	call := func(userAgent string) {
		t.Helper()
		got := e.send(http.DefaultClient, http.MethodGet, agentapi.MePath, nil,
			map[string]string{"Authorization": "Bearer " + credential, "User-Agent": userAgent})
		want(t, got, http.StatusOK)
	}

	call(agentapi.UserAgent("v1.3.0"))
	if got := version(); got != "v1.3.0" {
		t.Errorf("version after an upgraded call %q, want v1.3.0", got)
	}
	call("curl/8.5.0")
	if got := version(); got != "v1.3.0" {
		t.Errorf("version after a call without one %q, want v1.3.0", got)
	}
}

// An enrollment token expires after 24 hours; a new one works.
func TestEnrollmentTokenExpires(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, enrollment := admin.create("nas")

	e.now = e.now.Add(EnrollmentTTL)
	got := e.agent(http.MethodPost, "/api/agent/v1/enroll", enrollment.Token, "203.0.113.7", report)
	want(t, got, http.StatusUnauthorized)

	got = admin.do(http.MethodPost, agentPath(a.ID, "/enrollment-token"), nil)
	want(t, got, http.StatusOK)
	fresh := decode[Enrollment](t, got.body["enrollment"])
	e.now = e.now.Add(EnrollmentTTL - time.Second)
	e.enroll(fresh.Token)
}

// Revoking an agent makes its next request fail with 401, and enrolling
// again with a new token replaces the old credential.
func TestRevoke(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, enrollment := admin.create("nas")
	old := e.enroll(enrollment.Token)

	got := admin.do(http.MethodPost, agentPath(a.ID, "/enrollment-token"), nil)
	want(t, got, http.StatusOK)
	if s := decode[Agent](t, got.body["agent"]).Status; s != StatusOnline {
		t.Errorf("status %s after a new token, want online until it is used", s)
	}
	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", old, "203.0.113.7", nil), http.StatusOK)
	credential := e.enroll(decode[Enrollment](t, got.body["enrollment"]).Token)
	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", old, "203.0.113.7", nil), http.StatusUnauthorized)
	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil), http.StatusOK)

	want(t, admin.do(http.MethodDelete, agentPath(a.ID, ""), nil), http.StatusNoContent)
	got = e.agent(http.MethodGet, "/api/agent/v1/me", credential, "203.0.113.7", nil)
	want(t, got, http.StatusUnauthorized)
	if got.body["code"] != "unauthenticated" {
		t.Errorf("revoked answer %s", got.raw)
	}
	want(t, admin.do(http.MethodDelete, agentPath(a.ID, ""), nil), http.StatusNotFound)
}

// Agent routes take only a bearer token: no header, another scheme or a
// session cookie gets 401.
func TestAgentRoutesNeedBearer(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	_, enrollment := admin.create("nas")
	credential := e.enroll(enrollment.Token)

	want(t, e.agent(http.MethodGet, "/api/agent/v1/me", "", "203.0.113.7", nil), http.StatusUnauthorized)
	want(t, admin.do(http.MethodGet, "/api/agent/v1/me", nil), http.StatusUnauthorized)
	got := e.send(http.DefaultClient, http.MethodGet, "/api/agent/v1/me", nil, map[string]string{"Authorization": "Basic " + credential})
	want(t, got, http.StatusUnauthorized)
	got = e.send(http.DefaultClient, http.MethodGet, "/api/agent/v1/me", nil, map[string]string{"Authorization": "bearer " + credential})
	want(t, got, http.StatusOK)
	want(t, e.agent(http.MethodPost, "/api/agent/v1/enroll", "", "203.0.113.7", report), http.StatusUnauthorized)
}

// Members can't list agents, make tokens or change anything: the routes
// that show tokens are admin only.
func TestMembersSeeNoAgents(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	member := e.signUp("ada@example.com", auth.RoleMember)
	a, _ := admin.create("nas")

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/agents"},
		{http.MethodPost, "/api/admin/agents"},
		{http.MethodPatch, agentPath(a.ID, "")},
		{http.MethodDelete, agentPath(a.ID, "")},
		{http.MethodPost, agentPath(a.ID, "/enrollment-token")},
	} {
		got := member.do(r.method, r.path, map[string]string{"name": "x"})
		want(t, got, http.StatusForbidden)
		if strings.Contains(got.raw, "token\"") || got.body["code"] != "admin_only" {
			t.Errorf("%s %s: %s", r.method, r.path, got.raw)
		}
		anon := e.send(http.DefaultClient, r.method, r.path, nil, nil)
		want(t, anon, http.StatusUnauthorized)
	}
}

func TestUpdate(t *testing.T) {
	e := newEnv(t)
	admin := e.signUp("root@example.com", auth.RoleAdmin)
	a, _ := admin.create("nas")
	admin.create("Pi")

	var channel int64
	if err := e.pool.QueryRow(t.Context(), `
		INSERT INTO notification_channels (name, type, config, created_at, updated_at)
		VALUES ('Hook', 'webhook', '{"url": "https://hooks.example.com"}', $1, $1) RETURNING id`, e.now).Scan(&channel); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		body   map[string]any
		status int
		field  string
	}{
		{"nothing to change", map[string]any{}, http.StatusBadRequest, ""},
		{"empty name", map[string]any{"name": "  "}, http.StatusUnprocessableEntity, "name"},
		{"long name", map[string]any{"name": strings.Repeat("x", MaxNameLength+1)}, http.StatusUnprocessableEntity, "name"},
		{"taken name, other case", map[string]any{"name": "pi"}, http.StatusConflict, "name"},
		{"unknown channel", map[string]any{"local_alert_channel_ids": []int64{channel, channel + 1}}, http.StatusUnprocessableEntity, "local_alert_channel_ids"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := admin.do(http.MethodPatch, agentPath(a.ID, ""), tt.body)
			want(t, got, tt.status)
			if fields, _ := got.body["fields"].(map[string]any); tt.field != "" && fields[tt.field] == nil {
				t.Errorf("fields %v, want %s", got.body["fields"], tt.field)
			}
		})
	}

	got := admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{
		"name": "Basement NAS", "allow_local_alerts": true, "local_alert_channel_ids": []int64{channel, channel},
	})
	want(t, got, http.StatusOK)
	u := decode[Agent](t, got.body["agent"])
	if u.Name != "Basement NAS" || !u.AllowLocalAlerts || len(u.LocalAlertChannelIDs) != 1 || u.LocalAlertChannelIDs[0] != channel {
		t.Errorf("updated %+v", u)
	}
	// A missing field stays as it is.
	got = admin.do(http.MethodPatch, agentPath(a.ID, ""), map[string]any{"allow_local_alerts": false})
	want(t, got, http.StatusOK)
	if u := decode[Agent](t, got.body["agent"]); u.Name != "Basement NAS" || u.AllowLocalAlerts || len(u.LocalAlertChannelIDs) != 1 {
		t.Errorf("after a partial change %+v", u)
	}

	want(t, admin.do(http.MethodPatch, "/api/admin/agents/999", map[string]any{"name": "x"}), http.StatusNotFound)
	want(t, admin.do(http.MethodPatch, "/api/admin/agents/abc", map[string]any{"name": "x"}), http.StatusNotFound)
	want(t, admin.do(http.MethodPost, "/api/admin/agents/999/enrollment-token", nil), http.StatusNotFound)
	got = admin.do(http.MethodPost, "/api/admin/agents", map[string]string{"name": "PI"})
	want(t, got, http.StatusConflict)
	if got.body["code"] != "name_taken" {
		t.Errorf("taken name answer %s", got.raw)
	}
}

// Enrollment is limited per client IP, so tokens can't be guessed at
// speed; other IPs are not held up.
func TestEnrollRateLimit(t *testing.T) {
	e := newEnv(t)
	for range 10 {
		want(t, e.agent(http.MethodPost, "/api/agent/v1/enroll", "guess", "198.51.100.1", report), http.StatusUnauthorized)
	}
	got := e.agent(http.MethodPost, "/api/agent/v1/enroll", "guess", "198.51.100.1", report)
	want(t, got, http.StatusTooManyRequests)
	want(t, e.agent(http.MethodPost, "/api/agent/v1/enroll", "guess", "198.51.100.2", report), http.StatusUnauthorized)
}

func TestReported(t *testing.T) {
	tests := []struct{ in, want string }{
		{" v1.2.3 ", "v1.2.3"},
		{"nas\n\x00local\x7f", "naslocal"},
		{"bad\xffutf8", "badutf8"},
		{strings.Repeat("é", maxReported+5), strings.Repeat("é", maxReported)},
	}
	for _, tt := range tests {
		if got := reported(tt.in); got != tt.want {
			t.Errorf("reported(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
