package display

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/ratelimit"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The secrets a public display must never show.
var secrets = []string{"hunter2", "intranet", "acme", "10.1.2.3", "connection refused", "key=abc", "web-01.lan", "http"}

// visit sends a request without a session or CSRF token, as a screen.
func (e *env) visit(path string) answer {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, e.srv.URL+path, http.NoBody)
	if err != nil {
		e.t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	a := answer{status: res.StatusCode}
	a.raw, _ = io.ReadAll(res.Body)
	_ = json.Unmarshal(a.raw, &a.body)
	return a
}

// secretMonitor stores an http monitor that is down, with a URL that holds
// credentials, a location and a failing result, and returns its id.
func (e *env) secretMonitor(name string) int64 {
	e.t.Helper()
	ctx := e.t.Context()
	q := store.New(e.pool)
	row, err := q.CreateMonitor(ctx, store.CreateMonitorParams{
		Name: name, Type: "http", Config: []byte(`{"url": "https://ops:hunter2@intranet.acme.internal:8443/health?key=abc"}`),
		IntervalSeconds: 60, TimeoutSeconds: 10, Tags: []string{}, Confirmation: "quorum", Now: time.Now(),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := q.SetMonitorStatus(ctx, store.SetMonitorStatusParams{Status: "down", Now: time.Now(), ID: row.ID}); err != nil {
		e.t.Fatal(err)
	}
	if err := q.CreateMonitorLocation(ctx, store.CreateMonitorLocationParams{MonitorID: row.ID, Location: "master", NextRunAt: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
	latency := int32(42)
	err = q.InsertCheckResult(ctx, store.InsertCheckResultParams{
		MonitorID: row.ID, CheckedAt: time.Now(), Status: "down", LatencyMs: &latency,
		Message: "dial tcp 10.1.2.3:8443: connection refused", Source: "master", MonitorDown: true,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return row.ID
}

// screenDisplay makes a display with access, one group holding monitors
// and the servers, and returns its id.
func (b *browser) screenDisplay(slug, access string, monitors []int64, agents []int64) int64 {
	t := b.e.t
	t.Helper()
	got := b.do(http.MethodPost, "/api/displays", map[string]any{"slug": slug, "name": "Office " + slug, "access": access})
	want(t, got, http.StatusCreated)
	id := displayOf(t, got).ID
	ms := make([]map[string]any, len(monitors))
	for i, m := range monitors {
		ms[i] = map[string]any{"monitor_id": m}
	}
	ss := make([]map[string]any, len(agents))
	for i, a := range agents {
		ss[i] = map[string]any{"agent_id": a}
	}
	want(t, b.do(http.MethodPut, path(id, "/contents"), map[string]any{
		"groups": []map[string]any{{"name": "Empty", "monitors": []any{}}, {"name": "Core", "monitors": ms}}, "servers": ss,
	}), http.StatusOK)
	return id
}

// newToken makes a token for a display and returns its id and the token.
func (b *browser) newToken(id int64, label string) (int64, string) {
	t := b.e.t
	t.Helper()
	got := b.do(http.MethodPost, path(id, "/tokens"), map[string]string{"label": label})
	want(t, got, http.StatusCreated)
	secret, _ := got.body["secret"].(string)
	if len(secret) < 20 {
		t.Fatalf("secret = %q", secret)
	}
	tok := got.body["token"].(map[string]any)
	return int64(tok["id"].(float64)), secret
}

func keys(t *testing.T, v any) []string {
	t.Helper()
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	out := make([]string, 0, len(obj))
	for k := range obj {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func wantKeys(t *testing.T, what string, v any, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := keys(t, v); !slices.Equal(got, want) {
		t.Errorf("%s has keys %v, want exactly %v", what, got, want)
	}
}

func first(t *testing.T, v any) any {
	t.Helper()
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		t.Fatalf("%v is not a list with an item", v)
	}
	return list[0]
}

// The public JSON has exactly what a public status page would show: no
// URL, host, message, location, type or id, whoever reads it.
func TestPublicScreenShape(t *testing.T) {
	e, admin := newEnv(t)
	api := e.secretMonitor("API")
	server := e.agent("web-01.lan")
	id := admin.screenDisplay("lobby", "public", []int64{api}, []int64{server})
	_, secret := admin.newToken(id, "Lobby TV")

	for _, p := range []string{"/api/public/displays/lobby", "/api/display-token/" + secret} {
		got := e.visit(p)
		want(t, got, http.StatusOK)
		wantKeys(t, p, got.body, "display", "status", "groups", "servers", "incidents", "maintenance")
		wantKeys(t, p+" display", got.body["display"], "slug", "name", "template", "access", "theme",
			"low_power", "pixel_shift", "dim_schedule", "alert", "alert_repeat_minutes", "updated_at")
		group := first(t, got.body["groups"])
		wantKeys(t, p+" group", group, "name", "monitors")
		if name := group.(map[string]any)["name"]; name != "Core" {
			t.Errorf("%s: first group %v, want Core (the empty group left out)", p, name)
		}
		wantKeys(t, p+" monitor", first(t, group.(map[string]any)["monitors"]), "key", "name", "status", "status_since")
		wantKeys(t, p+" server", first(t, got.body["servers"]), "key", "name", "status")
		if got.body["status"] != "major_outage" {
			t.Errorf("%s: status %v", p, got.body["status"])
		}
		raw := strings.ReplaceAll(string(got.raw), "web-01.lan", "")
		for _, s := range secrets {
			if strings.Contains(raw, s) {
				t.Errorf("%s shows %q: %s", p, s, got.raw)
			}
		}
	}
}

// A token display shows its internal details through a token, and has no
// public link.
func TestPrivateScreen(t *testing.T) {
	e, admin := newEnv(t)
	e.s.UseServers(fakeServers{})
	api := e.secretMonitor("API")
	server := e.agent("web-01")
	id := admin.screenDisplay("noc", "token", []int64{api}, []int64{server})
	_, secret := admin.newToken(id, "NOC")

	want(t, e.visit("/api/public/displays/noc"), http.StatusNotFound)
	want(t, e.visit("/api/public/displays/nowhere"), http.StatusNotFound)
	want(t, e.visit("/api/display-token/WRONGTOKENWRONGTOKENWRONGT"), http.StatusNotFound)

	got := e.visit("/api/display-token/" + secret)
	want(t, got, http.StatusOK)
	var screen PrivateScreen
	decode(t, got.body, &screen)
	if len(screen.Groups) != 1 || len(screen.Groups[0].Monitors) != 1 {
		t.Fatalf("groups = %+v", screen.Groups)
	}
	m := screen.Groups[0].Monitors[0]
	if m.Key != 0 || m.Name != "API" || m.Status != "down" || m.Type != "http" {
		t.Errorf("monitor = %+v", m)
	}
	if m.Target != "https://intranet.acme.internal:8443/health" {
		t.Errorf("target = %q, want the URL without credentials or query", m.Target)
	}
	if m.LastMessage != "dial tcp 10.1.2.3:8443: connection refused" || m.LastLatencyMs == nil || *m.LastLatencyMs != 42 {
		t.Errorf("last result = %q, %v", m.LastMessage, m.LastLatencyMs)
	}
	if len(m.Locations) != 1 || m.Locations[0].Location != "master" || m.Locations[0].LastMessage == "" {
		t.Errorf("locations = %+v", m.Locations)
	}
	if len(screen.Servers) != 1 || screen.Servers[0].Hostname != "web-01.lan" || screen.Servers[0].Latest == nil {
		t.Errorf("servers = %+v", screen.Servers)
	}

	// Made public, the token reads the public data.
	want(t, admin.do(http.MethodPatch, path(id, ""), map[string]string{"access": "public"}), http.StatusOK)
	got = e.visit("/api/display-token/" + secret)
	want(t, got, http.StatusOK)
	if strings.Contains(string(got.raw), "intranet") {
		t.Errorf("a token of a public display shows internal details: %s", got.raw)
	}
}

// fakeServers knows every server as web-01.lan with a sample.
type fakeServers struct{}

func (fakeServers) ServersOf(_ context.Context, ids []int64) (map[int64]monitor.Server, error) {
	out := map[int64]monitor.Server{}
	for _, id := range ids {
		out[id] = monitor.Server{ID: id, Name: "web-01", Status: "online", Hostname: "web-01.lan", Latest: &monitor.ServerSample{CPUPercent: 12}}
	}
	return out, nil
}

func TestTokens(t *testing.T) {
	e, admin := newEnv(t)
	id := admin.screenDisplay("wall", "token", nil, nil)

	wantFields(t, admin.do(http.MethodPost, path(id, "/tokens"), map[string]string{"label": "  "}), "label")
	wantFields(t, admin.do(http.MethodPost, path(id, "/tokens"), map[string]string{"label": strings.Repeat("x", 101)}), "label")
	want(t, admin.do(http.MethodPost, path(999999, "/tokens"), map[string]string{"label": "TV"}), http.StatusNotFound)
	want(t, admin.do(http.MethodGet, path(999999, "/tokens"), nil), http.StatusNotFound)

	tv, tvSecret := admin.newToken(id, " Kitchen TV ")
	_, hallSecret := admin.newToken(id, "Hall")
	var list struct{ Tokens []Token }
	got := admin.do(http.MethodGet, path(id, "/tokens"), nil)
	want(t, got, http.StatusOK)
	decode(t, got.body, &list)
	if len(list.Tokens) != 2 || list.Tokens[0].Label != "Kitchen TV" || list.Tokens[0].LastUsedAt != nil {
		t.Fatalf("tokens = %+v", list.Tokens)
	}
	if strings.Contains(string(got.raw), tvSecret) {
		t.Fatal("the list shows a token")
	}

	want(t, e.visit("/api/display-token/"+tvSecret), http.StatusOK)
	decode(t, admin.do(http.MethodGet, path(id, "/tokens"), nil).body, &list)
	if list.Tokens[0].LastUsedAt == nil || list.Tokens[1].LastUsedAt != nil {
		t.Errorf("after a use, tokens = %+v", list.Tokens)
	}

	want(t, admin.do(http.MethodDelete, path(id, "/tokens/"+itoa(tv)), nil), http.StatusNoContent)
	want(t, e.visit("/api/display-token/"+tvSecret), http.StatusNotFound)
	want(t, e.visit("/api/display-token/"+hallSecret), http.StatusOK)
	want(t, admin.do(http.MethodDelete, path(id, "/tokens/"+itoa(tv)), nil), http.StatusNotFound)
	want(t, admin.do(http.MethodDelete, path(id, "/tokens/nope"), nil), http.StatusNotFound)

	// Another display's token can't be revoked through this one.
	other := admin.screenDisplay("other", "token", nil, nil)
	otherTok, otherSecret := admin.newToken(other, "Other")
	want(t, admin.do(http.MethodDelete, path(id, "/tokens/"+itoa(otherTok)), nil), http.StatusNotFound)
	want(t, e.visit("/api/display-token/"+otherSecret), http.StatusOK)

	for range MaxTokens - 1 {
		admin.newToken(id, "More")
	}
	want(t, admin.do(http.MethodPost, path(id, "/tokens"), map[string]string{"label": "One too many"}), http.StatusConflict)

	// Deleting the display takes its tokens.
	want(t, admin.do(http.MethodDelete, path(id, ""), nil), http.StatusNoContent)
	want(t, e.visit("/api/display-token/"+hallSecret), http.StatusNotFound)

	// Members can't manage tokens.
	member := e.signUp("bob@example.com", "member")
	want(t, member.do(http.MethodGet, path(other, "/tokens"), nil), http.StatusForbidden)
	want(t, member.do(http.MethodPost, path(other, "/tokens"), map[string]string{"label": "x"}), http.StatusForbidden)
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// stream is an open display stream.
type stream struct {
	t      *testing.T
	events chan [2]string
	cancel context.CancelFunc
	// hello is the data of the stream's hello.
	hello string
}

// openStream opens a display stream, waiting for the hub to listen, and
// reads its hello.
func (e *env) openStream(p string) *stream {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ctx, cancel := context.WithCancel(e.t.Context())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+p, http.NoBody)
		if err != nil {
			e.t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed below, or by the reader
		if err != nil {
			e.t.Fatal(err)
		}
		if res.StatusCode == http.StatusServiceUnavailable && time.Now().Before(deadline) {
			res.Body.Close()
			cancel()
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if res.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			cancel()
			e.t.Fatalf("stream %s: status %d: %s", p, res.StatusCode, body)
		}
		s := &stream{t: e.t, events: make(chan [2]string, 16), cancel: cancel}
		e.t.Cleanup(cancel)
		go func() {
			defer res.Body.Close()
			defer close(s.events)
			sc := bufio.NewScanner(res.Body)
			var name string
			for sc.Scan() {
				line := sc.Text()
				switch {
				case strings.HasPrefix(line, "event: "):
					name = strings.TrimPrefix(line, "event: ")
				case strings.HasPrefix(line, "data: "):
					s.events <- [2]string{name, strings.TrimPrefix(line, "data: ")}
				}
			}
		}()
		name, data := s.next()
		if name != "hello" {
			e.t.Fatalf("first event %q, want hello", name)
		}
		s.hello = data
		return s
	}
}

// next returns the next event, or fails after a while.
func (s *stream) next() (string, string) {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		if !ok {
			s.t.Fatal("the stream ended")
		}
		return ev[0], ev[1]
	case <-time.After(5 * time.Second):
		s.t.Fatal("no event")
	}
	return "", ""
}

// ends checks that the stream ends.
func (s *stream) ends() {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		if ok {
			s.t.Fatalf("got %v, want the end", ev)
		}
	case <-time.After(5 * time.Second):
		s.t.Fatal("the stream is still open")
	}
}

// quiet checks that no event comes for a moment.
func (s *stream) quiet() {
	s.t.Helper()
	select {
	case ev := <-s.events:
		s.t.Fatalf("got %v, want nothing", ev)
	case <-time.After(200 * time.Millisecond):
	}
}

func (e *env) notify(channel, payload string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), "SELECT pg_notify($1, $2)", channel, payload); err != nil {
		e.t.Fatal(err)
	}
}

// Streams carry their display's events only, with what its access allows,
// and a revoked token's stream ends at once while the others go on.
func TestStreams(t *testing.T) {
	e, admin := newEnv(t)
	other := e.monitor("Other")
	api := e.secretMonitor("API")
	db := e.secretMonitor("DB")
	server := e.agent("web-01")
	public := admin.screenDisplay("lobby", "public", []int64{api, db}, []int64{server})
	private := admin.screenDisplay("noc", "token", []int64{db}, nil)
	revoked, revokedSecret := admin.newToken(private, "Revoked")
	_, keptSecret := admin.newToken(private, "Kept")

	pub := e.openStream("/api/public/displays/lobby/events")
	gone := e.openStream("/api/display-token/" + revokedSecret + "/events")
	kept := e.openStream("/api/display-token/" + keptSecret + "/events")

	state := `{"monitor_id":%d,"from":"up","to":"down","at":"2026-12-13T10:00:00Z","message":"dial tcp 10.1.2.3:8443: connection refused"}`
	e.notify("monitor_state", strings.Replace(state, "%d", itoa(other), 1))
	e.notify("monitor_state", strings.Replace(state, "%d", itoa(db), 1))
	if name, data := pub.next(); name != "monitor" || data != `{"key":1,"status":"down","at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("public stream: %s %s", name, data)
	}
	if name, data := kept.next(); name != "monitor" || !strings.Contains(data, `"key":0`) || !strings.Contains(data, "connection refused") {
		t.Errorf("token stream: %s %s", name, data)
	}
	gone.next()

	check := `{"monitor_id":` + itoa(db) + `,"location":"master","checked_at":"2026-12-13T10:00:00Z","status":"down","latency_ms":null,"message":"connection refused","maintenance":false,"monitor_down":true}`
	e.notify("check_result", check)
	e.notify("agent_state", `{"agent_id":`+itoa(server)+`,"name":"web-01","from":"online","to":"offline","at":"2026-12-13T10:00:00Z"}`)
	if name, data := pub.next(); name != "server" || data != `{"key":0,"status":"offline","from":"online","at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("public stream: %s %s, want the server and no check", name, data)
	}
	if name, data := kept.next(); name != "check" || !strings.Contains(data, `"location":"master"`) {
		t.Errorf("token stream: %s %s", name, data)
	}
	gone.next()

	want(t, admin.do(http.MethodDelete, path(private, "/tokens/"+itoa(revoked)), nil), http.StatusNoContent)
	if name, _ := gone.next(); name != "changed" {
		t.Errorf("revoked stream: %s, want changed", name)
	}
	gone.ends()
	kept.quiet()
	pub.quiet()

	// A change of the contents ends the display's streams.
	want(t, admin.do(http.MethodPut, path(public, "/contents"), map[string]any{"groups": []any{}, "servers": []any{}}), http.StatusOK)
	if name, _ := pub.next(); name != "changed" {
		t.Errorf("public stream: %s, want changed", name)
	}
	pub.ends()
	kept.quiet()

	// Made public, the display's token streams end; so they do when it is
	// deleted.
	want(t, admin.do(http.MethodPatch, path(private, ""), map[string]string{"access": "public"}), http.StatusOK)
	if name, _ := kept.next(); name != "changed" {
		t.Errorf("token stream: %s, want changed", name)
	}
	kept.ends()

	// A stream of a display that isn't there answers 404.
	res := e.visit("/api/display-token/" + revokedSecret + "/events")
	want(t, res, http.StatusNotFound)
	want(t, e.visit("/api/public/displays/nowhere/events"), http.StatusNotFound)
}

func TestScreenRateLimit(t *testing.T) {
	e, admin := newEnv(t)
	admin.screenDisplay("lobby", "public", nil, nil)
	id := admin.screenDisplay("noc", "token", nil, nil)
	_, secret := admin.newToken(id, "TV")
	e.s.readByIP = ratelimit.New(time.Hour, 3)
	e.s.readByToken = ratelimit.New(time.Hour, 1)
	e.s.streamByIP = ratelimit.New(time.Hour, 1)

	want(t, e.visit("/api/display-token/"+secret), http.StatusOK)
	// The token's own limit: one read.
	want(t, e.visit("/api/display-token/"+secret), http.StatusTooManyRequests)
	want(t, e.visit("/api/public/displays/lobby"), http.StatusOK)
	// The address's limit: three reads, wrong tokens and public ones too.
	got := e.visit("/api/display-token/WRONG")
	want(t, got, http.StatusTooManyRequests)

	e.openStream("/api/public/displays/lobby/events")
	want(t, e.visit("/api/public/displays/lobby/events"), http.StatusTooManyRequests)
}

func TestTarget(t *testing.T) {
	for _, c := range []struct{ typ, config, want string }{
		{"http", `{"url":"https://u:p@example.com/x?token=1#f"}`, "https://example.com/x"},
		{"http", `{"url":"not a url"}`, ""},
		{"tcp", `{"host":"db.lan","port":5432}`, "db.lan:5432"},
		{"tcp", `{"host":"::1","port":22}`, "[::1]:22"},
		{"ping", `{"host":"10.0.0.1"}`, "10.0.0.1"},
		{"dns", `{"hostname":"example.com"}`, "example.com"},
		{"docker", `{"container":"web"}`, "web"},
		{"push", `{}`, ""},
		{"http", `nope`, ""},
	} {
		if got := target(c.typ, []byte(c.config)); got != c.want {
			t.Errorf("target(%s, %s) = %q, want %q", c.typ, c.config, got, c.want)
		}
	}
}
