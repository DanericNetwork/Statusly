package settings

import (
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	// The distroless image has no zone database, so time_zone needs this one.
	_ "time/tzdata"
)

// The catalog: every setting, grouped by topic. A Name is the settings table
// key, so it never changes once released. Each setting also goes in
// .env.example with a short comment.

// Site.
var (
	SiteName        = define(spec[string]{Name: "site_name", Env: "SITE_NAME", Default: "Statusly", Check: siteName})
	PublicURL       = define(spec[string]{Name: "public_url", Env: "PUBLIC_URL", Check: httpURL})
	DefaultLanguage = define(spec[string]{Name: "default_language", Env: "DEFAULT_LANGUAGE", Default: "nl", Options: []string{"nl", "en", "de"}})
	TimeZone        = define(spec[string]{Name: "time_zone", Env: "TIME_ZONE", Default: "Europe/Amsterdam", Check: timeZone})
	// NoIndex asks search engines not to index the site.
	NoIndex = define(spec[bool]{Name: "noindex", Env: "NOINDEX"})
)

// Accounts.
var (
	// SignupOpen lets anyone make an account. Off by default, because one
	// instance is shared by everyone who can reach it.
	SignupOpen = define(spec[bool]{Name: "signup_open", Env: "SIGNUP_OPEN"})
)

// Operations.
var (
	LogLevel = define(spec[string]{Name: "log_level", Env: "LOG_LEVEL", Default: "info", Options: []string{"debug", "info", "warn", "error"}})
)

func siteName(s string) error {
	switch n := utf8.RuneCountInString(strings.TrimSpace(s)); {
	case n == 0:
		return errors.New("can't be empty")
	case n > 100:
		return errors.New("is longer than 100 characters")
	}
	return nil
}

func httpURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be a full http:// or https:// address")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must not have a user, query or fragment")
	}
	return nil
}

func timeZone(s string) error {
	if s == "" || s == "Local" {
		return errors.New("must be an IANA time zone such as Europe/Amsterdam")
	}
	if _, err := time.LoadLocation(s); err != nil {
		return errors.New("must be an IANA time zone such as Europe/Amsterdam")
	}
	return nil
}
