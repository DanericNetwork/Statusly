package statuspage

import (
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
)

// A page's header and footer HTML are links, text or a banner above and
// below the page. They are sanitized here, with an allow-list, when they
// are saved and again whenever a page is served, so the web app can put
// them into the page as they are. The web app never sanitizes them itself:
// the rules live in one place.

// MaxCustomHTMLBytes is the most header or footer HTML a page may have, in
// bytes, both as sent and once sanitized. The migration checks the same.
const MaxCustomHTMLBytes = 16 * 1024

// imageSrcPattern is the src an image may have: an https address, or a path
// on this site. Not protocol-relative (//host), nor /\host, which browsers
// read the same way.
var imageSrcPattern = regexp.MustCompile(`^(?:https://|/(?:[^/\\]|$))`)

// htmlPolicy is the allow-list. Anything else, such as style, on*
// handlers, script, iframe, form or a javascript: address, is removed; the
// text of a removed element stays, apart from script and style. Links to
// other sites open in a new tab, with rel="nofollow noopener".
var htmlPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("a", "p", "br", "strong", "em", "span", "div", "ul", "ol", "li", "h2", "h3", "h4", "img")
	p.AllowAttrs("class", "title").Globally()
	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("src").Matching(imageSrcPattern).OnElements("img")
	p.AllowURLSchemes("https", "http", "mailto", "tel")
	p.AllowRelativeURLs(true)
	p.RequireParseableURLs(true)
	p.RequireNoFollowOnFullyQualifiedLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}()

// fragmentContext is the element the HTML is parsed in: the page puts it
// in a div.
var fragmentContext = &nethtml.Node{Type: nethtml.ElementNode, Data: "div", DataAtom: atom.Div}

// SanitizeHTML returns s with only what the allow-list permits, and every
// element closed: it is parsed as a fragment and written again, so a stray
// closing tag can't close an element of the page around it. It is
// idempotent: sanitizing its result changes nothing.
func SanitizeHTML(s string) string {
	clean := htmlPolicy.Sanitize(s)
	nodes, err := nethtml.ParseFragment(strings.NewReader(clean), fragmentContext)
	if err != nil {
		// Reading from a string fails only on a parser bug; show nothing
		// rather than HTML that may be unbalanced.
		return ""
	}
	var b strings.Builder
	for _, n := range nodes {
		if err := nethtml.Render(&b, n); err != nil {
			return ""
		}
	}
	return b.String()
}

// TextToHTML returns plain text as HTML that shows it the same: escaped as
// the sanitizer writes text, with each line break a <br/>. Migration 00030
// turned the old footer text into footer HTML by the same rule.
func TextToHTML(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	return strings.ReplaceAll(html.EscapeString(text), "\n", "<br/>\n")
}

// checkHTML returns what is wrong with a page's header or footer HTML, or
// "". What the allow-list doesn't permit isn't a problem: it is removed.
func checkHTML(s string) string {
	if len(s) > MaxCustomHTMLBytes || len(SanitizeHTML(s)) > MaxCustomHTMLBytes {
		return "Use at most " + strconv.Itoa(MaxCustomHTMLBytes/1024) + " KB of HTML."
	}
	return ""
}

// htmlPreview is a body of POST /api/status-pages/html-preview, and its
// answer: the editor's header and footer HTML, sanitized as a save would.
type htmlPreview struct {
	HeaderHTML string `json:"header_html"`
	FooterHTML string `json:"footer_html"`
}

// serveHTMLPreview sanitizes the editor's unsaved HTML, so its preview
// shows exactly what the public page will.
func (s *Service) serveHTMLPreview(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var in htmlPreview
	if !readJSON(w, r, &in) {
		return
	}
	fields := map[string]string{}
	if msg := checkHTML(in.HeaderHTML); msg != "" {
		fields["header_html"] = msg
	}
	if msg := checkHTML(in.FooterHTML); msg != "" {
		fields["footer_html"] = msg
	}
	if len(fields) > 0 {
		writeInvalid(w, fields)
		return
	}
	writeJSON(w, http.StatusOK, htmlPreview{HeaderHTML: SanitizeHTML(in.HeaderHTML), FooterHTML: SanitizeHTML(in.FooterHTML)})
}
