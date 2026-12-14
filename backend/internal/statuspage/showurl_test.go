package statuspage

import (
	"bytes"
	"context"
	"net/http"
	"testing"
)

func TestShowURL(t *testing.T) {
	e := newEnv(t)
	shown, hidden, own := e.monitor("shown"), e.monitor("hidden"), e.monitor("own")
	_, err := e.pool.Exec(context.Background(),
		`UPDATE monitors SET config = '{"url": "https://user:hunter2@example.com/health?token=hunter2"}'`)
	if err != nil {
		t.Fatal(err)
	}
	// A tcp monitor checks no web address; its own URL shows instead.
	_, err = e.pool.Exec(context.Background(),
		`UPDATE monitors SET type = 'tcp', config = '{"host": "example.com", "port": 25565}', public_url = 'https://example.com/play'
		WHERE id = $1`, own)
	if err != nil {
		t.Fatal(err)
	}
	p := e.create(map[string]any{"slug": "urls", "title": "URLs", "published": true})
	on := mon(shown)
	on["show_url"] = true
	ownOn := mon(own)
	ownOn["show_url"] = true
	groups := groupsOf(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(group("", on, mon(hidden), ownOn))))
	if m := groups[0].Monitors; !m[0].ShowURL || m[1].ShowURL || !m[2].ShowURL {
		t.Fatalf("layout = %+v", m)
	}

	a := e.visit(http.MethodGet, "/api/public/status/urls")
	want(t, a, http.StatusOK)
	if bytes.Contains(a.raw, []byte("hunter2")) {
		t.Errorf("the public page holds a secret: %s", a.raw)
	}
	var page PublicPage
	decode(t, a.body["status_page"], &page)
	m := page.Groups[0].Monitors
	if m[0].URL == nil || *m[0].URL != "https://example.com/health" || m[1].URL != nil {
		t.Errorf("urls = %v, %v", m[0].URL, m[1].URL)
	}
	if m[2].URL == nil || *m[2].URL != "https://example.com/play" {
		t.Errorf("own url = %v, want https://example.com/play", m[2].URL)
	}
}
