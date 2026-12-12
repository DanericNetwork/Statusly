package statuspage

import (
	"net/http"
	"strings"
	"testing"
)

func TestCheckCSS(t *testing.T) {
	tests := []struct {
		name string
		css  string
		ok   bool
	}{
		{"empty", "", true},
		{"plain rules", ".sl-page { --sl-accent: #e11d48; }", true},
		{"https import in url()", `@import url("https://fonts.googleapis.com/css2?family=Inter");`, true},
		{"https import quoted", `@import 'https://example.com/a.css';`, true},
		{"https import bare url()", `@import url(https://example.com/a.css);`, true},
		{"https import in capitals", `@IMPORT "HTTPS://example.com/a.css";`, true},
		{"http import", `@import url("http://example.com/a.css");`, false},
		{"relative import", `@import "theme.css";`, false},
		{"protocol-relative import", `@import url(//example.com/a.css);`, false},
		{"data import", `@import url(data:text/css,body{});`, false},
		{"second import is http", `@import "https://a.example/x.css"; @import "http://b.example/y.css";`, false},
		{"closing style tag", `.a{} </style><script>alert(1)</script>`, false},
		{"closing style tag in capitals", `.a{} </STYLE>`, false},
		{"exactly the limit", strings.Repeat("a", MaxCustomCSSBytes), true},
		{"over the limit", strings.Repeat("a", MaxCustomCSSBytes+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := checkCSS(tt.css); (got == "") != tt.ok {
				t.Errorf("checkCSS = %q, want ok %v", got, tt.ok)
			}
		})
	}
}

func TestCustomCSS(t *testing.T) {
	e := newEnv(t)
	css := ".sl-page { --sl-accent: #e11d48; }"
	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "custom_css": css, "published": true})
	if p.CustomCSS != css || p.AllowExternal {
		t.Fatalf("created %+v", p)
	}
	other := e.create(map[string]any{"slug": "other", "title": "Other", "published": true})

	// The public data names the CSS by a versioned URL and never holds it.
	got := e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	if strings.Contains(string(got.raw), "--sl-accent") {
		t.Errorf("public data holds the CSS: %s", got.raw)
	}
	url, _ := got.body["status_page"].(map[string]any)["custom_css_url"].(string)
	if !strings.HasPrefix(url, "/api/public/status/acme/custom.css?v=") {
		t.Fatalf("custom_css_url = %q", url)
	}
	if h := got.header.Get(ExternalResourcesHeader); h != "block" {
		t.Errorf("%s = %q, want block", ExternalResourcesHeader, h)
	}

	sheet := e.visit(http.MethodGet, url)
	want(t, sheet, http.StatusOK)
	if string(sheet.raw) != css {
		t.Errorf("custom.css = %q, want %q", sheet.raw, css)
	}
	if ct := sheet.header.Get("Content-Type"); ct != "text/css; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if cc := sheet.header.Get("Cache-Control"); cc != customCSSCacheControl {
		t.Errorf("Cache-Control %q", cc)
	}

	// Another page has none of it.
	got = e.visit(http.MethodGet, "/api/public/status/other")
	if v := got.body["status_page"].(map[string]any)["custom_css_url"]; v != nil {
		t.Errorf("other page's custom_css_url = %v, want null", v)
	}
	sheet = e.visit(http.MethodGet, "/api/public/status/other/custom.css")
	want(t, sheet, http.StatusOK)
	if len(sheet.raw) != 0 {
		t.Errorf("other page's custom.css = %q", sheet.raw)
	}

	// A change gives a new URL; allowing external resources says so on HEAD too.
	changed := e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"custom_css": "body { color: red; }", "allow_external_resources": true})
	want(t, changed, http.StatusOK)
	head := e.visit(http.MethodHead, "/api/public/status/acme")
	if h := head.header.Get(ExternalResourcesHeader); h != "allow" {
		t.Errorf("HEAD %s = %q, want allow", ExternalResourcesHeader, h)
	}
	got = e.visit(http.MethodGet, "/api/public/status/acme")
	if next, _ := got.body["status_page"].(map[string]any)["custom_css_url"].(string); next == url || next == "" {
		t.Errorf("custom_css_url after a change = %q, was %q", next, url)
	}

	// Refused CSS keeps the old one.
	bad := e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"custom_css": `@import "http://evil.example/x.css";`})
	want(t, bad, http.StatusUnprocessableEntity)
	if _, ok := bad.body["fields"].(map[string]any)["custom_css"]; !ok {
		t.Errorf("no custom_css problem: %s", bad.raw)
	}

	// A draft's CSS is as unknown as its page.
	want(t, e.do(http.MethodPatch, pagePath(other.ID, ""), map[string]any{"published": false}), http.StatusOK)
	want(t, e.visit(http.MethodGet, "/api/public/status/other/custom.css"), http.StatusNotFound)
}
