package statuspage

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
)

func TestSanitizeHTML(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// Kept.
		{"empty", "", ""},
		{"plain text", "Questions? Mail us.", "Questions? Mail us."},
		{"allowed elements", "<div><h2>A</h2><h3>B</h3><h4>C</h4><p><strong>s</strong> <em>e</em> <span>x</span><br/></p><ul><li>1</li></ul><ol><li>2</li></ol></div>",
			"<div><h2>A</h2><h3>B</h3><h4>C</h4><p><strong>s</strong> <em>e</em> <span>x</span><br/></p><ul><li>1</li></ul><ol><li>2</li></ol></div>"},
		{"class and title", `<p class="note" title="Hi">x</p>`, `<p class="note" title="Hi">x</p>`},
		{"relative link stays in the tab", `<a href="/status/acme/history">History</a>`, `<a href="/status/acme/history">History</a>`},
		{"external link opens a new tab", `<a href="https://example.com">Home</a>`, `<a href="https://example.com" rel="nofollow noopener" target="_blank">Home</a>`},
		{"http link", `<a href="http://example.com">Home</a>`, `<a href="http://example.com" rel="nofollow noopener" target="_blank">Home</a>`},
		{"own rel and target are replaced", `<a href="https://example.com" rel="opener" target="_self">x</a>`, `<a href="https://example.com" rel="nofollow noopener" target="_blank">x</a>`},
		{"mailto link", `<a href="mailto:help@example.com">Mail</a>`, `<a href="mailto:help@example.com">Mail</a>`},
		{"https image", `<img src="https://example.com/b.png" alt="Banner">`, `<img src="https://example.com/b.png" alt="Banner"/>`},
		{"same-site image", `<img src="/api/public/status/acme/logo" alt="">`, `<img src="/api/public/status/acme/logo" alt=""/>`},
		{"escaped text", `<p>Fish &amp; chips "today"</p>`, `<p>Fish &amp; chips &#34;today&#34;</p>`},

		// Removed, the rest kept.
		{"img onerror", `<p>Hi</p><img src=x onerror=alert(1)>`, `<p>Hi</p>`},
		{"script", `<p>Hi</p><script>alert(1)</script><p>there</p>`, `<p>Hi</p><p>there</p>`},
		{"script in capitals", `<SCRIPT>alert(1)</SCRIPT>ok`, `ok`},
		{"script with src", `<script src="https://evil.example/x.js"></script>ok`, `ok`},
		{"unclosed script", `ok<script>alert(1)`, `ok`},
		{"style element", `<style>body{display:none}</style>ok`, `ok`},
		{"style attribute", `<p style="position:fixed;inset:0">x</p>`, `<p>x</p>`},
		{"onclick", `<div onclick="alert(1)">x</div>`, `<div>x</div>`},
		{"onmouseover in capitals", `<span ONMOUSEOVER="alert(1)">x</span>`, `<span>x</span>`},
		{"javascript link", `<a href="javascript:alert(1)">x</a>`, `x`},
		{"javascript link in mixed case", `<a href="JaVaScRiPt:alert(1)">x</a>`, `x`},
		{"javascript link with spaces", `<a href="  javascript:alert(1)">x</a>`, `x`},
		{"javascript link with entities", `<a href="&#106;avascript:alert(1)">x</a>`, `x`},
		{"javascript link with a tab", "<a href=\"java\tscript:alert(1)\">x</a>", `x`},
		{"vbscript link", `<a href="vbscript:msgbox(1)">x</a>`, `x`},
		{"data link", `<a href="data:text/html,<script>alert(1)</script>">x</a>`, `x`},
		{"data image", `<img src="data:image/svg+xml;base64,PHN2Zz4=" alt="a">`, `<img alt="a"/>`},
		{"http image", `<img src="http://example.com/b.png" alt="a">`, `<img alt="a"/>`},
		{"protocol-relative image", `<img src="//evil.example/b.png" alt="a">`, `<img alt="a"/>`},
		{"backslash image", `<img src="/\evil.example/b.png" alt="a">`, `<img alt="a"/>`},
		{"relative image", `<img src="b.png" alt="a">`, `<img alt="a"/>`},
		{"javascript image", `<img src="javascript:alert(1)" alt="a">`, `<img alt="a"/>`},
		{"iframe", `<iframe src="https://evil.example"></iframe>ok`, `ok`},
		{"form and input", `<form action="https://evil.example"><input name="password"><button>Go</button></form>`, `Go`},
		{"object and embed", `<object data="x.swf"></object><embed src="x.swf">ok`, `ok`},
		{"svg with onload", `<svg onload="alert(1)"><circle r="1"></circle></svg>ok`, `ok`},
		{"math with link", `<math><a href="javascript:alert(1)">x</a></math>`, `x`},
		{"meta refresh", `<meta http-equiv="refresh" content="0;url=https://evil.example">ok`, `ok`},
		{"base", `<base href="https://evil.example/">ok`, `ok`},
		{"link stylesheet", `<link rel="stylesheet" href="https://evil.example/x.css">ok`, `ok`},
		{"id attribute", `<div id="sl-page">x</div>`, `<div>x</div>`},
		{"table", `<table><tr><td>x</td></tr></table>`, `x`},
		{"html comment", `<!-- <script>alert(1)</script> -->ok`, `ok`},
		{"broken tag", `<img src="/a.png" alt="x" <script>alert(1)</script>`, `<img src="/a.png" alt="x"/>alert(1)`},
		{"closing a wrapper", `<p>x</div></footer><script>alert(1)</script>`, `<p>x</p>`},
		{"unclosed elements", `<div><ul><li>a<li>b`, `<div><ul><li>a</li><li>b</li></ul></div>`},
		{"block in a paragraph", `<p>a<div>b</div></p>`, `<p>a</p><div>b</div><p></p>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.in)
			if got != tt.want {
				t.Errorf("SanitizeHTML(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
			if again := SanitizeHTML(got); again != got {
				t.Errorf("not idempotent: %q became %q", got, again)
			}
		})
	}
}

func TestCheckHTML(t *testing.T) {
	tests := []struct {
		name string
		html string
		ok   bool
	}{
		{"empty", "", true},
		{"exactly the limit", strings.Repeat("a", MaxCustomHTMLBytes), true},
		{"over the limit", strings.Repeat("a", MaxCustomHTMLBytes+1), false},
		{"over the limit once escaped", strings.Repeat("&", MaxCustomHTMLBytes/4), false},
		{"over the limit but mostly removed", "ok" + strings.Repeat("<script></script>", MaxCustomHTMLBytes/16), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := checkHTML(tt.html); (got == "") != tt.ok {
				t.Errorf("checkHTML = %q, want ok %v", got, tt.ok)
			}
		})
	}
}

func TestTextToHTML(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"Questions? Mail us.", "Questions? Mail us."},
		{`Fish & "chips" <b>'n</b>`, "Fish &amp; &#34;chips&#34; &lt;b&gt;&#39;n&lt;/b&gt;"},
		{"one\ntwo\r\nthree\rfour", "one<br/>\ntwo<br/>\nthree<br/>\nfour"},
	}
	for _, tt := range tests {
		got := TextToHTML(tt.in)
		if got != tt.want {
			t.Errorf("TextToHTML(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if again := SanitizeHTML(got); again != got {
			t.Errorf("sanitizing %q gives %q", got, again)
		}
	}
}

func TestCustomHTML(t *testing.T) {
	e := newEnv(t)
	header := `<div class="banner"><a href="https://example.com">Home</a></div><script>alert(1)</script>`
	footer := `<p>Help: <a href="/support" onclick="alert(1)">support</a></p><img src=x onerror=alert(1)>`
	p := e.create(map[string]any{"slug": "acme", "title": "Acme", "header_html": header, "footer_html": footer, "published": true})

	// Saving keeps what the allow-list permits.
	wantHeader := `<div class="banner"><a href="https://example.com" rel="nofollow noopener" target="_blank">Home</a></div>`
	wantFooter := `<p>Help: <a href="/support">support</a></p>`
	if p.HeaderHTML != wantHeader || p.FooterHTML != wantFooter {
		t.Fatalf("saved header %q, footer %q", p.HeaderHTML, p.FooterHTML)
	}
	got := e.visit(http.MethodGet, "/api/public/status/acme")
	want(t, got, http.StatusOK)
	page := got.body["status_page"].(map[string]any)
	if page["header_html"] != wantHeader || page["footer_html"] != wantFooter {
		t.Errorf("public header %q, footer %q", page["header_html"], page["footer_html"])
	}

	// HTML that got into the database some other way is sanitized when it
	// is served.
	if _, err := e.pool.Exec(t.Context(), `UPDATE status_pages SET footer_html = '<p>ok</p><script>alert(1)</script>' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	got = e.visit(http.MethodGet, "/api/public/status/acme")
	if f := got.body["status_page"].(map[string]any)["footer_html"]; f != "<p>ok</p>" {
		t.Errorf("public footer = %q", f)
	}
	got = e.do(http.MethodGet, pagePath(p.ID, ""), nil)
	if f := pageOf(t, got).FooterHTML; f != "<p>ok</p>" {
		t.Errorf("editor footer = %q", f)
	}

	// Too much HTML is refused, and the old HTML stays.
	got = e.do(http.MethodPatch, pagePath(p.ID, ""), map[string]any{"header_html": strings.Repeat("x", MaxCustomHTMLBytes+1)})
	want(t, got, http.StatusUnprocessableEntity)
	if _, ok := fields(got)["header_html"]; !ok {
		t.Errorf("fields = %v", fields(got))
	}
	got = e.do(http.MethodGet, pagePath(p.ID, ""), nil)
	if h := pageOf(t, got).HeaderHTML; h != wantHeader {
		t.Errorf("header after a refused change = %q", h)
	}
}

func TestHTMLPreview(t *testing.T) {
	e := newEnv(t)
	got := e.do(http.MethodPost, "/api/status-pages/html-preview", map[string]string{
		"header_html": `<h2 onclick="x">Hi</h2>`, "footer_html": `<a href="javascript:alert(1)">x</a><script>y</script>`,
	})
	want(t, got, http.StatusOK)
	if got.body["header_html"] != "<h2>Hi</h2>" || got.body["footer_html"] != "x" {
		t.Errorf("preview = %v", got.body)
	}

	got = e.do(http.MethodPost, "/api/status-pages/html-preview", map[string]string{"footer_html": strings.Repeat("x", MaxCustomHTMLBytes+1)})
	want(t, got, http.StatusUnprocessableEntity)
	if _, ok := fields(got)["footer_html"]; !ok || len(fields(got)) != 1 {
		t.Errorf("fields = %v", fields(got))
	}

	// Signed out, it is refused.
	e.client.Jar = nil
	got = e.do(http.MethodPost, "/api/status-pages/html-preview", map[string]string{"header_html": "x"})
	want(t, got, http.StatusUnauthorized)
}

// TestFooterTextMigration checks that migration 00030 turns the old plain
// footer text into footer HTML that shows the same text, and back.
func TestFooterTextMigration(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	logger := slog.New(slog.DiscardHandler)
	if err := database.MigrateTo(t.Context(), pool, logger, 29); err != nil {
		t.Fatal(err)
	}
	text := "Run by Acme & Co. <b>\"Fish\"</b> 'n chips\nSecond line"
	_, err := pool.Exec(t.Context(), `INSERT INTO status_pages
		(slug, title, style, theme, show_uptime, show_response_times, history_days, footer_text, published, noindex, created_at, updated_at)
		VALUES ('acme', 'Acme', 'bars', 'auto', true, false, 90, $1, true, false, now(), now()),
		       ('none', 'None', 'bars', 'auto', true, false, 90, '', true, false, now(), now())`, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.MigrateTo(t.Context(), pool, logger, 30); err != nil {
		t.Fatal(err)
	}
	var footer, empty string
	if err := pool.QueryRow(t.Context(), `SELECT footer_html FROM status_pages WHERE slug = 'acme'`).Scan(&footer); err != nil {
		t.Fatal(err)
	}
	if want := TextToHTML(text); footer != want {
		t.Errorf("footer_html = %q, want %q", footer, want)
	}
	if SanitizeHTML(footer) != footer {
		t.Errorf("the sanitizer changes the migrated footer %q", footer)
	}
	if err := pool.QueryRow(t.Context(), `SELECT footer_html FROM status_pages WHERE slug = 'none'`).Scan(&empty); err != nil || empty != "" {
		t.Errorf("empty footer = %q, %v", empty, err)
	}

	if err := database.MigrateTo(t.Context(), pool, logger, 29); err != nil {
		t.Fatal(err)
	}
	var back string
	if err := pool.QueryRow(t.Context(), `SELECT footer_text FROM status_pages WHERE slug = 'acme'`).Scan(&back); err != nil {
		t.Fatal(err)
	}
	if back != text {
		t.Errorf("footer_text after going back = %q, want %q", back, text)
	}
}
