// Package configdoc reads and writes the config file: a readable JSON
// document with the monitors, status pages, notification channels and
// maintenance windows of an instance, for templates, test setups or
// keeping the config in git. It holds no secrets and no history; for a
// whole instance, see internal/transfer.
//
// Every object has a ref, which an import matches on: a status page's slug,
// and for the others a slug of the name (title for a window) made unique
// with -2, -3, ... in the order the objects were made. Objects refer to
// each other by ref, and to agents by name.
//
// An import changes the matched objects and adds the others; it deletes
// nothing. It runs in one transaction, through the same writes as the
// editors, and a preview is the same import rolled back.
//
// docs/statusly.config.v1.schema.json describes the format for editors;
// keep it in step with the types here.
package configdoc

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Format names this version of the file. A change that an older import
// can't read gets a new version.
const Format = "statusly.config/v1"

// Document is a config file.
type Document struct {
	Format             string              `json:"format"`
	Monitors           []Monitor           `json:"monitors"`
	StatusPages        []StatusPage        `json:"status_pages"`
	Channels           []Channel           `json:"channels"`
	MaintenanceWindows []MaintenanceWindow `json:"maintenance_windows"`
}

// A field left out of an object takes the value a new object gets in the
// editor; an export writes every field. A secret in a config is written as
// a Secret.

// Monitor is a monitor. It runs on this server when Master is true, and on
// the agents named in Agents; with neither given, it runs on this server.
// Channels left out are the default channels for a new monitor, and the
// current links for one the import matches. PublicURL is the address
// status pages show for it instead of the one it checks.
type Monitor struct {
	Ref             string          `json:"ref"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Config          json.RawMessage `json:"config,omitempty"`
	IntervalSeconds *int32          `json:"interval_seconds,omitempty"`
	TimeoutSeconds  *int32          `json:"timeout_seconds,omitempty"`
	Retries         *int32          `json:"retries,omitempty"`
	Paused          *bool           `json:"paused,omitempty"`
	Tags            *[]string       `json:"tags,omitempty"`
	Master          *bool           `json:"master,omitempty"`
	Agents          *[]string       `json:"agents,omitempty"`
	Confirmation    *string         `json:"confirmation,omitempty"`
	PublicURL       *string         `json:"public_url,omitempty"`
	Channels        *[]string       `json:"channels,omitempty"`
}

// StatusPage is a status page; its ref is its slug. Groups left out leave
// a matched page's layout as it is.
type StatusPage struct {
	Ref               string  `json:"ref"`
	Title             string  `json:"title"`
	Description       *string `json:"description,omitempty"`
	Style             *string `json:"style,omitempty"`
	AccentColor       *string `json:"accent_color,omitempty"`
	Theme             *string `json:"theme,omitempty"`
	ShowUptime        *bool   `json:"show_uptime,omitempty"`
	ShowResponseTimes *bool   `json:"show_response_times,omitempty"`
	HistoryDays       *int    `json:"history_days,omitempty"`
	HeaderHTML        *string `json:"header_html,omitempty"`
	FooterHTML        *string `json:"footer_html,omitempty"`
	// FooterText is the plain footer of files from before footer_html; it
	// is read as footer_html when that is left out, and never written.
	FooterText    *string `json:"footer_text,omitempty"`
	Published     *bool   `json:"published,omitempty"`
	Noindex       *bool   `json:"noindex,omitempty"`
	CustomCSS     *string `json:"custom_css,omitempty"`
	AllowExternal *bool   `json:"allow_external_resources,omitempty"`
	// PasswordProtected shows the page only to visitors with one of its
	// passwords, which the file doesn't hold; left out, a page keeps its
	// protection.
	PasswordProtected *bool    `json:"password_protected,omitempty"`
	Groups            *[]Group `json:"groups,omitempty"`
}

// Group is a section of a status page, in order; an empty name shows its
// monitors without a heading.
type Group struct {
	Name     string        `json:"name"`
	Monitors []PageMonitor `json:"monitors"`
}

// PageMonitor is a monitor on a page, by ref. DisplayName replaces its
// name there, and ShowURL shows the address it checks.
type PageMonitor struct {
	Monitor     string  `json:"monitor"`
	DisplayName *string `json:"display_name,omitempty"`
	ShowURL     bool    `json:"show_url,omitempty"`
}

// Channel is a notification channel.
type Channel struct {
	Ref       string          `json:"ref"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Config    json.RawMessage `json:"config,omitempty"`
	IsDefault *bool           `json:"is_default,omitempty"`
	Enabled   *bool           `json:"enabled,omitempty"`
}

// MaintenanceWindow is a maintenance window. StartsAt is a wall-clock time
// in TimeZone, such as 2026-12-13T02:00. It covers the monitors in
// Monitors, every monitor run from this server when Master is true, and
// every monitor run from the agents in Agents.
type MaintenanceWindow struct {
	Ref             string    `json:"ref"`
	Title           string    `json:"title"`
	Description     *string   `json:"description,omitempty"`
	Recurrence      *string   `json:"recurrence,omitempty"`
	StartsAt        string    `json:"starts_at"`
	DurationMinutes *int      `json:"duration_minutes,omitempty"`
	Weekdays        *[]int    `json:"weekdays,omitempty"`
	DayOfMonth      *int      `json:"day_of_month,omitempty"`
	TimeZone        *string   `json:"time_zone,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
	Notify          *bool     `json:"notify,omitempty"`
	Monitors        *[]string `json:"monitors,omitempty"`
	Master          *bool     `json:"master,omitempty"`
	Agents          *[]string `json:"agents,omitempty"`
}

// Secret stands in for a secret setting in a config: an export writes
// {"secret": true, "value": null}. An import that finds a value, here or
// as a plain string in its place, stores it encrypted; without one, a
// matched object keeps its stored secret and a new one has none.
type Secret struct {
	Secret bool    `json:"secret"`
	Value  *string `json:"value"`
}

// maxRef bounds a ref made from a name, like a status page's slug.
const maxRef = 63

// Ref returns the ref a name gives: lower case, accents dropped, and every
// run of other characters a single dash. A name with no letters or digits
// gives fallback.
func Ref(name, fallback string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
		if b.Len() >= maxRef {
			break
		}
	}
	ref := strings.TrimRight(b.String(), "-")
	if len(ref) > maxRef {
		ref = strings.TrimRight(ref[:maxRef], "-")
	}
	if ref == "" {
		return fallback
	}
	return ref
}

// Refs returns the refs of names in order: the first of a ref keeps it,
// later ones get -2, -3, ... as Ref gives the same for both.
func Refs(names []string, fallback string) []string {
	used := make(map[string]bool, len(names))
	out := make([]string, len(names))
	for i, name := range names {
		base := Ref(name, fallback)
		ref := base
		for n := 2; used[ref]; n++ {
			ref = base + "-" + strconv.Itoa(n)
		}
		used[ref] = true
		out[i] = ref
	}
	return out
}

// refFits reports whether ref is one Refs can give for name: the name's
// own ref, perhaps with a number after it.
func refFits(ref, name, fallback string) bool {
	base := Ref(name, fallback)
	if ref == base {
		return true
	}
	rest, ok := strings.CutPrefix(ref, base+"-")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(rest)
	return err == nil && n >= 2 && strconv.Itoa(n) == rest
}
