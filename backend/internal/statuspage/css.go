package statuspage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// A page's custom CSS is its own stylesheet, served on its own at
// /api/public/status/{slug}/custom.css and loaded after the built-in
// styles. It is never inlined into the page's HTML, so it can't break out
// into markup. What it may load from other sites is up to the page's
// Content-Security-Policy, which the web app sets from
// ExternalResourcesHeader.

// MaxCustomCSSBytes is the most custom CSS a page may have, in bytes. The
// migration checks the same.
const MaxCustomCSSBytes = 64 * 1024

// ExternalResourcesHeader tells the web app, on a published page's public
// answer (HEAD too), whether its custom CSS may load images and fonts from
// other sites: "allow" or "block".
const ExternalResourcesHeader = "X-Statusly-External-Resources"

// customCSSCacheControl is long, like an image's: the URL changes with the
// CSS (?v=), so a kept copy is never out of date for long.
const customCSSCacheControl = "public, max-age=86400"

// importPattern finds an @import and the URL after it, quoted or in url().
var importPattern = regexp.MustCompile(`(?i)@import\s*(?:url\(\s*)?(?:"([^"]*)"|'([^']*)'|([^\s"');]*))`)

// checkCSS returns what is wrong with a page's custom CSS, or "". It is a
// basic check: the Content-Security-Policy is what keeps the CSS from
// loading what it shouldn't.
func checkCSS(css string) string {
	if len(css) > MaxCustomCSSBytes {
		return "Use at most " + strconv.Itoa(MaxCustomCSSBytes/1024) + " KB of CSS."
	}
	if strings.Contains(strings.ToLower(css), "</style") {
		return "Remove the closing style tag: the CSS can't contain one."
	}
	for _, m := range importPattern.FindAllStringSubmatch(css, -1) {
		url := m[1] + m[2] + m[3]
		if !strings.HasPrefix(strings.ToLower(url), "https://") {
			return "@import only https:// addresses."
		}
	}
	return ""
}

// cssVersion is a short hash of css, for its URL.
func cssVersion(css string) string {
	sum := sha256.Sum256([]byte(css))
	return hex.EncodeToString(sum[:8])
}

// customCSSURL is where a page's custom CSS is served, versioned, or nil
// when it has none.
func customCSSURL(slug, css string) *string {
	if css == "" {
		return nil
	}
	url := fmt.Sprintf("/api/public/status/%s/custom.css?v=%s", slug, cssVersion(css))
	return &url
}

// externalResources is the ExternalResourcesHeader value for a page.
func externalResources(allow bool) string {
	if allow {
		return "allow"
	}
	return "block"
}

// serveCustomCSS answers with a published page's custom CSS; an empty
// stylesheet when it has none, so a stale link does no harm. A protected
// page's needs access, and isn't kept by a shared cache.
func (s *Service) serveCustomCSS(w http.ResponseWriter, r *http.Request) {
	row, ok := s.published(w, r)
	if !ok {
		return
	}
	if !s.unlocked(w, r, row) {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(row.CustomCss)))
	if row.PasswordProtected {
		h.Set("Cache-Control", "private, no-store")
	} else {
		h.Set("Cache-Control", customCSSCacheControl)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(row.CustomCss))
	}
}
