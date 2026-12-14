package monitor

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
)

// MaxPublicURLLength bounds a monitor's own public URL.
const MaxPublicURLLength = 2048

// PublicURL is the address of a monitor as a status page may show it: own,
// the URL set on the monitor, when there is one, or else the URL an http
// monitor checks, without its user, password, query and fragment, which can
// hold secrets. It is nil for a monitor of another type without its own.
func PublicURL(typ string, config []byte, own *string) *string {
	if own != nil {
		return own
	}
	if typ != httpcheck.Type {
		return nil
	}
	var c struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(config, &c) != nil {
		return nil
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	s := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	return &s
}

// checkPublicURL returns what is wrong with a monitor's own public URL, or
// "". "" itself is no URL: the status pages fall back to the checked one.
// The URL shows as it is typed, so it must be a web address a visitor can
// open, and carries no sign-in details.
func checkPublicURL(s string) string {
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > MaxPublicURLLength {
		return "Use at most " + strconv.Itoa(MaxPublicURLLength) + " characters."
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(s, " \t\r\n") {
		return "Enter a URL that starts with http:// or https://."
	}
	if u.User != nil {
		return "Leave the user and password out: everyone who opens a status page sees this URL."
	}
	return ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// nullable is nil for "", which the database stores as NULL.
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
