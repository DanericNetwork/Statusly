package display

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func rotationPath(id int64, rest string) string {
	return "/api/display-rotations/" + itoa(id) + rest
}

// newRotation makes a rotation and returns its id.
func (b *browser) newRotation(body map[string]any) int64 {
	t := b.e.t
	t.Helper()
	got := b.do(http.MethodPost, "/api/display-rotations", body)
	want(t, got, http.StatusCreated)
	return int64(got.body["rotation"].(map[string]any)["id"].(float64))
}

func items(pairs ...int64) []map[string]any {
	out := []map[string]any{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, map[string]any{"display_id": pairs[i], "seconds": pairs[i+1]})
	}
	return out
}

func TestRotationCreateUpdateDelete(t *testing.T) {
	e, admin := newEnv(t)
	lobby := admin.screenDisplay("lobby", "public", nil, nil)
	noc := admin.screenDisplay("noc", "token", nil, nil)

	got := admin.do(http.MethodPost, "/api/display-rotations", map[string]any{
		"slug": " Office ", "name": " Office ", "items": items(lobby, 30, noc, 60),
	})
	want(t, got, http.StatusCreated)
	rot := got.body["rotation"].(map[string]any)
	if rot["slug"] != "office" || rot["name"] != "Office" || rot["access"] != "token" || rot["stop_on_problem"] != true {
		t.Errorf("created: %v", rot)
	}
	id := int64(rot["id"].(float64))

	// A rotation's slug is apart from the displays'.
	admin.newRotation(map[string]any{"slug": "lobby", "name": "Lobby"})

	got = admin.do(http.MethodGet, rotationPath(id, ""), nil)
	want(t, got, http.StatusOK)
	if s := string(got.raw); !strings.Contains(s, `"items":[{"display_id":`+itoa(lobby)+`,"seconds":30},{"display_id":`+itoa(noc)+`,"seconds":60}]`) {
		t.Errorf("read: %s", s)
	}

	got = admin.do(http.MethodPatch, rotationPath(id, ""), map[string]any{"stop_on_problem": false, "items": items(noc, 10)})
	want(t, got, http.StatusOK)
	rot = got.body["rotation"].(map[string]any)
	if rot["stop_on_problem"] != false || rot["slug"] != "office" || len(rot["items"].([]any)) != 1 {
		t.Errorf("updated: %v", rot)
	}

	got = admin.do(http.MethodGet, "/api/display-rotations", nil)
	want(t, got, http.StatusOK)
	list := got.body["rotations"].([]any)
	if len(list) != 2 || list[1].(map[string]any)["displays"] != 1.0 {
		t.Errorf("list: %s", got.raw)
	}

	// Deleting a display takes it out of its rotations.
	want(t, admin.do(http.MethodDelete, path(noc, ""), nil), http.StatusNoContent)
	got = admin.do(http.MethodGet, rotationPath(id, ""), nil)
	if _, ok := got.body["rotation"].(map[string]any)["items"]; ok {
		t.Errorf("after the display's delete: %s", got.raw)
	}

	want(t, admin.do(http.MethodDelete, rotationPath(id, ""), nil), http.StatusNoContent)
	want(t, admin.do(http.MethodGet, rotationPath(id, ""), nil), http.StatusNotFound)
	want(t, admin.do(http.MethodDelete, rotationPath(id, ""), nil), http.StatusNotFound)

	viewer := e.signUp("bob@example.com", "member")
	want(t, viewer.do(http.MethodGet, "/api/display-rotations", nil), http.StatusForbidden)
}

func TestRotationValidation(t *testing.T) {
	_, admin := newEnv(t)
	lobby := admin.screenDisplay("lobby", "public", nil, nil)
	noc := admin.screenDisplay("noc", "token", nil, nil)

	got := admin.do(http.MethodPost, "/api/display-rotations", map[string]any{
		"slug": "t", "name": "", "access": "everyone",
		"items": items(lobby, 4, lobby, 3601),
	})
	want(t, got, http.StatusUnprocessableEntity)
	wantFields(t, got, "slug", "name", "access", "items.0.seconds", "items.1.display_id", "items.1.seconds")

	got = admin.do(http.MethodPost, "/api/display-rotations", map[string]any{
		"slug": "wall", "name": "Wall", "items": items(lobby, 30, 999999, 30),
	})
	want(t, got, http.StatusUnprocessableEntity)
	wantFields(t, got, "items.1.display_id")

	// A public rotation may hold only public displays.
	got = admin.do(http.MethodPost, "/api/display-rotations", map[string]any{
		"slug": "wall", "name": "Wall", "access": "public", "items": items(lobby, 30, noc, 30),
	})
	want(t, got, http.StatusUnprocessableEntity)
	wantFields(t, got, "items.1.display_id")

	id := admin.newRotation(map[string]any{"slug": "wall", "name": "Wall", "access": "public", "items": items(lobby, 30)})
	got = admin.do(http.MethodPost, "/api/display-rotations", map[string]any{"slug": "wall", "name": "Other"})
	want(t, got, http.StatusUnprocessableEntity)
	wantFields(t, got, "slug")

	// Nor can a display it shows turn private.
	got = admin.do(http.MethodPatch, path(lobby, ""), map[string]any{"access": "token"})
	want(t, got, http.StatusUnprocessableEntity)
	wantFields(t, got, "access")

	// With token access, the rotation may hold private displays, and they
	// may turn private.
	want(t, admin.do(http.MethodPatch, rotationPath(id, ""), map[string]any{"access": "token"}), http.StatusOK)
	want(t, admin.do(http.MethodPatch, path(lobby, ""), map[string]any{"access": "token"}), http.StatusOK)

	want(t, admin.do(http.MethodPatch, rotationPath(id, ""), map[string]any{}), http.StatusBadRequest)
}

// A rotation's screen reads all of its displays at once, each with what
// its own access allows.
func TestRotationScreen(t *testing.T) {
	e, admin := newEnv(t)
	api := e.secretMonitor("API")
	lobby := admin.screenDisplay("lobby", "public", []int64{api}, nil)
	noc := admin.screenDisplay("noc", "token", []int64{api}, nil)
	pub := admin.newRotation(map[string]any{"slug": "hall", "name": "Hall", "access": "public", "items": items(lobby, 20)})
	priv := admin.newRotation(map[string]any{"slug": "ops", "name": "Ops", "items": items(lobby, 20, noc, 40)})

	got := e.visit("/api/public/rotations/hall")
	want(t, got, http.StatusOK)
	for _, s := range secrets {
		if strings.Contains(string(got.raw), s) {
			t.Errorf("the public rotation shows %q: %s", s, got.raw)
		}
	}
	wantKeys(t, "rotation", got.body["rotation"], "access", "name", "slug", "stop_on_problem", "updated_at")
	if screens := got.body["screens"].([]any); len(screens) != 1 || screens[0].(map[string]any)["seconds"] != 20.0 {
		t.Errorf("screens: %s", got.raw)
	}

	// A token rotation isn't public, and opens only with a token.
	want(t, e.visit("/api/public/rotations/ops"), http.StatusNotFound)
	got = admin.do(http.MethodPost, rotationPath(priv, "/tokens"), map[string]string{"label": "TV"})
	want(t, got, http.StatusCreated)
	secret := got.body["secret"].(string)
	got = e.visit("/api/rotation-token/" + secret)
	want(t, got, http.StatusOK)
	screens := got.body["screens"].([]any)
	if len(screens) != 2 {
		t.Fatalf("screens: %s", got.raw)
	}
	first := screens[0].(map[string]any)["screen"].(map[string]any)["display"].(map[string]any)
	second := screens[1].(map[string]any)["screen"].(map[string]any)["display"].(map[string]any)
	if first["slug"] != "lobby" || second["slug"] != "noc" {
		t.Errorf("order: %v, %v", first["slug"], second["slug"])
	}
	// The public display shows what its public link would; the token one
	// its details.
	pubRaw, _ := json.Marshal(screens[0])
	privRaw, _ := json.Marshal(screens[1])
	if strings.Contains(string(pubRaw), "connection refused") || !strings.Contains(string(privRaw), "connection refused") {
		t.Errorf("details: %s", got.raw)
	}
	want(t, e.visit("/api/rotation-token/nope"), http.StatusNotFound)

	// The token's last use is recorded.
	got = admin.do(http.MethodGet, rotationPath(priv, "/tokens"), nil)
	if tok := got.body["tokens"].([]any)[0].(map[string]any); tok["last_used_at"] == nil {
		t.Errorf("token: %v", tok)
	}
	_ = pub
}

// One stream serves all of a rotation's displays: each display's events,
// marked with its place, and "changed" when the rotation or any of its
// displays changes.
func TestRotationStream(t *testing.T) {
	e, admin := newEnv(t)
	api := e.secretMonitor("API")
	db := e.secretMonitor("DB")
	server := e.agent("web-01")
	lobby := admin.screenDisplay("lobby", "public", []int64{api}, nil)
	noc := admin.screenDisplay("noc", "token", []int64{db, api}, []int64{server})
	rot := admin.newRotation(map[string]any{"slug": "ops", "name": "Ops", "items": items(lobby, 20, noc, 40)})
	revoked := admin.do(http.MethodPost, rotationPath(rot, "/tokens"), map[string]string{"label": "Revoked"})
	kept := admin.do(http.MethodPost, rotationPath(rot, "/tokens"), map[string]string{"label": "Kept"})
	revokedID := int64(revoked.body["token"].(map[string]any)["id"].(float64))

	gone := e.openStream("/api/rotation-token/" + revoked.body["secret"].(string) + "/events")
	s := e.openStream("/api/rotation-token/" + kept.body["secret"].(string) + "/events")
	read := e.visit("/api/rotation-token/" + kept.body["secret"].(string))
	if !strings.Contains(s.hello, read.body["rotation"].(map[string]any)["updated_at"].(string)) {
		t.Errorf("hello %s, data %s", s.hello, read.raw)
	}

	// A monitor on both displays makes an event for each, with its key
	// there; the token display's has its details.
	state := `{"monitor_id":` + itoa(api) + `,"from":"up","to":"down","at":"2026-12-13T10:00:00Z","message":"connection refused"}`
	e.notify("monitor_state", state)
	if name, data := s.next(); name != "monitor" || data != `{"screen":0,"key":0,"status":"down","at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("first: %s %s", name, data)
	}
	if name, data := s.next(); name != "monitor" || !strings.HasPrefix(data, `{"screen":1,"key":1,`) || !strings.Contains(data, "connection refused") {
		t.Errorf("second: %s %s", name, data)
	}
	gone.next()
	gone.next()

	e.notify("agent_state", `{"agent_id":`+itoa(server)+`,"name":"web-01","from":"online","to":"offline","at":"2026-12-13T10:00:00Z"}`)
	if name, data := s.next(); name != "server" || data != `{"screen":1,"key":0,"status":"offline","from":"online","at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("server: %s %s", name, data)
	}
	gone.next()

	// Notices come once for all.
	e.notify(incidentsChannel, "")
	if name, data := s.next(); name != "notices" || data != "{}" {
		t.Errorf("notices: %s %s", name, data)
	}
	s.quiet()
	gone.next()

	// A revoked token's stream ends; the other goes on.
	want(t, admin.do(http.MethodDelete, rotationPath(rot, "/tokens/"+itoa(revokedID)), nil), http.StatusNoContent)
	if name, _ := gone.next(); name != "changed" {
		t.Errorf("revoked: %s", name)
	}
	gone.ends()
	s.quiet()

	// A display's token changes nothing for the rotation; a change of one
	// of its displays ends its stream.
	admin.newToken(noc, "Elsewhere")
	want(t, admin.do(http.MethodDelete, path(noc, "/tokens/"+itoa(admin.newTokenID(noc))), nil), http.StatusNoContent)
	s.quiet()
	want(t, admin.do(http.MethodPatch, path(noc, ""), map[string]any{"name": "NOC"}), http.StatusOK)
	if name, _ := s.next(); name != "changed" {
		t.Errorf("display change: %s", name)
	}
	s.ends()

	// So does a change of the rotation itself.
	s = e.openStream("/api/rotation-token/" + kept.body["secret"].(string) + "/events")
	want(t, admin.do(http.MethodPatch, rotationPath(rot, ""), map[string]any{"items": items(noc, 40)}), http.StatusOK)
	if name, _ := s.next(); name != "changed" {
		t.Errorf("rotation change: %s", name)
	}
	s.ends()

	// A public rotation's stream has only public details.
	admin.newRotation(map[string]any{"slug": "hall", "name": "Hall", "access": "public", "items": items(lobby, 20)})
	p := e.openStream("/api/public/rotations/hall/events")
	e.notify("monitor_state", state)
	if name, data := p.next(); name != "monitor" || data != `{"screen":0,"key":0,"status":"down","at":"2026-12-13T10:00:00Z"}` {
		t.Errorf("public: %s %s", name, data)
	}
	want(t, e.visit("/api/public/rotations/ops/events"), http.StatusNotFound)
}

// newTokenID makes a display token and returns its id.
func (b *browser) newTokenID(id int64) int64 {
	tokenID, _ := b.newToken(id, "Spare")
	return tokenID
}

func TestOnScreen(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{}`, `{"screen":2}`},
		{`{"key":1}`, `{"screen":2,"key":1}`},
	} {
		if got := string(onScreen([]byte(c.in), 2)); got != c.want {
			t.Errorf("onScreen(%s) = %s, want %s", c.in, got, c.want)
		}
	}
}
