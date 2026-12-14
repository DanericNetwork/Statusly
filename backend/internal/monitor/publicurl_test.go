package monitor

import (
	"net/http"
	"testing"
)

func TestPublicURL(t *testing.T) {
	own := "https://status.example.com/game"
	for _, c := range []struct {
		typ, config string
		own         *string
		want        string
	}{
		{"http", `{"url":"https://example.com"}`, nil, "https://example.com"},
		{"http", `{"url":"http://example.com:8080/health"}`, nil, "http://example.com:8080/health"},
		{"http", `{"url":"https://user:secret@example.com/a%2Fb?token=secret#secret"}`, nil, "https://example.com/a%2Fb"},
		{"http", `{"url":"ftp://example.com"}`, nil, ""},
		{"http", `{"url":"example.com"}`, nil, ""},
		{"http", `{}`, nil, ""},
		{"tcp", `{"url":"https://example.com"}`, nil, ""},
		// The monitor's own URL wins, whatever the type.
		{"tcp", `{"host":"example.com","port":25565}`, &own, own},
		{"http", `{"url":"https://example.com/health"}`, &own, own},
	} {
		got := ""
		if u := PublicURL(c.typ, []byte(c.config), c.own); u != nil {
			got = *u
		}
		if got != c.want {
			t.Errorf("PublicURL(%q, %s, %v) = %q, want %q", c.typ, c.config, c.own, got, c.want)
		}
	}
}

func TestCheckPublicURL(t *testing.T) {
	for _, c := range []struct {
		url string
		ok  bool
	}{
		{"", true},
		{"https://example.com", true},
		{"http://play.example.com:8080/map?world=1#spawn", true},
		{"example.com", false},
		{"ftp://example.com", false},
		{"https://", false},
		{"javascript:alert(1)", false},
		{"https://user:secret@example.com", false},
		{"https://example.com/a b", false},
	} {
		if got := checkPublicURL(c.url) == ""; got != c.ok {
			t.Errorf("checkPublicURL(%q) ok = %v, want %v", c.url, got, c.ok)
		}
	}
}

func TestOwnPublicURL(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	body := validMonitor()
	body["public_url"] = "  https://example.com/game  "
	m := e.create(body)
	if m.PublicURL == nil || *m.PublicURL != "https://example.com/game" {
		t.Fatalf("public_url = %v, want it trimmed", m.PublicURL)
	}

	// A PATCH without it keeps it; an empty one removes it.
	got := e.do(http.MethodPatch, path(m, ""), map[string]any{"name": "Game"})
	want(t, got, http.StatusOK)
	if u := monitorOf(t, got).PublicURL; u == nil || *u != "https://example.com/game" {
		t.Errorf("after a PATCH without it, public_url = %v", u)
	}
	got = e.do(http.MethodPatch, path(m, ""), map[string]any{"public_url": " "})
	want(t, got, http.StatusOK)
	if u := monitorOf(t, got).PublicURL; u != nil {
		t.Errorf("after an empty one, public_url = %q, want null", *u)
	}
}
