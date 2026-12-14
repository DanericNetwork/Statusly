package statuspage

import (
	"bytes"
	"context"
	"net/http"
	"testing"
)

func TestShowURL(t *testing.T) {
	e := newEnv(t)
	shown, hidden := e.monitor("shown"), e.monitor("hidden")
	_, err := e.pool.Exec(context.Background(),
		`UPDATE monitors SET config = '{"url": "https://user:hunter2@example.com/health?token=hunter2"}'`)
	if err != nil {
		t.Fatal(err)
	}
	p := e.create(map[string]any{"slug": "urls", "title": "URLs", "published": true})
	on := mon(shown)
	on["show_url"] = true
	groups := groupsOf(t, e.do(http.MethodPut, pagePath(p.ID, "/layout"), layoutBody(group("", on, mon(hidden)))))
	if m := groups[0].Monitors; !m[0].ShowURL || m[1].ShowURL {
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
}
