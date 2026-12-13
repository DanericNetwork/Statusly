package display

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

func TestServerWallNeedsTokenAccess(t *testing.T) {
	_, admin := newEnv(t)
	refused := func(got answer) {
		t.Helper()
		want(t, got, http.StatusUnprocessableEntity)
		fields, _ := got.body["fields"].(map[string]any)
		if fields["template"] == nil {
			t.Errorf("fields = %v, want one for template", fields)
		}
	}
	refused(admin.do(http.MethodPost, "/api/displays", map[string]any{"slug": "wall", "name": "Wall", "template": "server_wall", "access": "public"}))

	got := admin.do(http.MethodPost, "/api/displays", map[string]any{"slug": "lobby", "name": "Lobby", "access": "public"})
	want(t, got, http.StatusCreated)
	lobby := displayOf(t, got).ID
	refused(admin.do(http.MethodPatch, path(lobby, ""), map[string]string{"template": "server_wall"}))

	got = admin.do(http.MethodPost, "/api/displays", map[string]any{"slug": "noc", "name": "NOC", "template": "server_wall"})
	want(t, got, http.StatusCreated)
	refused(admin.do(http.MethodPatch, path(displayOf(t, got).ID, ""), map[string]string{"access": "public"}))
}

// A server wall gets each server's monitors, and hears of their changes.
func TestServerWallMonitors(t *testing.T) {
	e, admin := newEnv(t)
	e.s.UseServers(fakeServers{})
	server := e.agent("web-01")
	onServer := e.monitor("Zeta on the server")
	host := e.monitor("Host ping")
	elsewhere := e.monitor("Elsewhere")
	q := store.New(e.pool)
	if err := q.CreateMonitorLocation(t.Context(), store.CreateMonitorLocationParams{MonitorID: onServer, Location: itoa(server), NextRunAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), "UPDATE monitors SET host_of_agent = $1 WHERE id = $2", server, host); err != nil {
		t.Fatal(err)
	}
	got := admin.do(http.MethodPost, "/api/displays", map[string]any{"slug": "noc", "name": "NOC", "template": "server_wall"})
	want(t, got, http.StatusCreated)
	id := displayOf(t, got).ID
	want(t, admin.do(http.MethodPut, path(id, "/contents"), map[string]any{
		"groups": []any{}, "servers": []map[string]any{{"agent_id": server}},
	}), http.StatusOK)
	_, secret := admin.newToken(id, "NOC")

	got = e.visit("/api/display-token/" + secret)
	want(t, got, http.StatusOK)
	var screen PrivateScreen
	decode(t, got.body, &screen)
	if len(screen.Servers) != 1 {
		t.Fatalf("servers = %+v", screen.Servers)
	}
	var names []string
	for _, m := range screen.Servers[0].Monitors {
		names = append(names, m.Name)
	}
	if !slices.Equal(names, []string{"Host ping", "Zeta on the server"}) {
		t.Errorf("server monitors = %v", names)
	}

	stream := e.openStream("/api/display-token/" + secret + "/events")
	state := `{"monitor_id":%d,"from":"up","to":"down","at":"2026-12-13T10:00:00Z","message":"x"}`
	e.notify("monitor_state", strings.Replace(state, "%d", itoa(elsewhere), 1))
	e.notify("monitor_state", strings.Replace(state, "%d", itoa(onServer), 1))
	if name, data := stream.next(); name != "server_sample" || data != `{"key":0,"checked_at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("stream: %s %s", name, data)
	}
}
