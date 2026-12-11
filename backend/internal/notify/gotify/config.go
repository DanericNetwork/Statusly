package gotify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a Gotify channel's config. The server and token are required.
type Config struct {
	// Server is the Gotify server's address, such as
	// https://gotify.example.com.
	Server string `json:"server"`
	// Token is an application's token, made under Apps in Gotify. It is a
	// secret: stored encrypted, never returned.
	Token string `json:"token"`
	// DownPriority and UpPriority are the priorities, 0 (min) to 10 (max),
	// of a monitor going down and coming back up. nil is the default: 8
	// for down, 5 for up.
	DownPriority *int `json:"down_priority"`
	UpPriority   *int `json:"up_priority"`
}

// Gotify's priorities, as its Android app treats them: 8 and up pops up,
// 4 to 7 makes a sound.
const (
	minPriority     = 0
	defaultPriority = 5
	highPriority    = 8
	maxPriority     = 10
)

// Limits on a config, so one channel stays small.
const (
	maxURL    = 2048
	maxSecret = 256
)

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	if msg := checkServer(c.Server); msg != "" {
		fields["server"] = msg
	}
	switch {
	case c.Token == "":
		fields["token"] = "Enter the app token."
	case utf8.RuneCountInString(c.Token) > maxSecret:
		fields["token"] = fmt.Sprintf("Use at most %d characters.", maxSecret)
	case strings.ContainsFunc(c.Token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		fields["token"] = "Enter the token without spaces."
	}
	if msg := checkPriority(c.DownPriority); msg != "" {
		fields["down_priority"] = msg
	}
	if msg := checkPriority(c.UpPriority); msg != "" {
		fields["up_priority"] = msg
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// checkServer checks the server's address, the base of the requests.
func checkServer(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "Enter the server's URL."
	}
	if len(raw) > maxURL {
		return fmt.Sprintf("Use at most %d characters.", maxURL)
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "Enter a valid URL."
	case u.Scheme != "http" && u.Scheme != "https":
		return "Use an http:// or https:// URL."
	case u.Host == "":
		return "Enter a URL with a host name."
	case u.User != nil:
		// The URL is not a secret, so credentials in it would be stored in
		// plain text.
		return "Credentials in the URL would be stored in plain text; use the app token."
	case u.RawQuery != "" || u.Fragment != "" || u.ForceQuery:
		return "Remove everything after the ? or # from the URL."
	}
	return ""
}

func checkPriority(p *int) string {
	if p != nil && (*p < minPriority || *p > maxPriority) {
		return fmt.Sprintf("Use %d (min) to %d (max).", minPriority, maxPriority)
	}
	return ""
}
