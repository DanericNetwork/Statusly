package ntfy

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is an ntfy channel's config. Only topic is required.
type Config struct {
	// Server is the ntfy server's address; "" is DefaultServer.
	Server string `json:"server"`
	// Topic is the topic the messages are published to.
	Topic string `json:"topic"`
	// Token is an access token, for a server or topic that needs one. It
	// is a secret: stored encrypted, never returned.
	Token string `json:"token"`
	// Username and Password log in instead of a token. The password is a
	// secret.
	Username string `json:"username"`
	Password string `json:"password"`
	// DownPriority and UpPriority are the priorities, 1 (min) to 5 (max),
	// of a monitor going down and coming back up. nil is the default:
	// high for down, default for up.
	DownPriority *int `json:"down_priority"`
	UpPriority   *int `json:"up_priority"`
	// Tags go on every message. A tag that is an emoji's short code, such
	// as "warning", shows as that emoji.
	Tags []string `json:"tags"`
	// Click is the address a tap on the notification opens; "" is the
	// monitor's page.
	Click string `json:"click"`
}

// DefaultServer is the public ntfy server, used when the config names none.
const DefaultServer = "https://ntfy.sh"

// ntfy's priorities.
const (
	minPriority     = 1
	defaultPriority = 3
	highPriority    = 4
	maxPriority     = 5
)

// Limits on a config, so one channel stays small.
const (
	maxURL      = 2048
	maxSecret   = 256
	maxUsername = 128
	maxTags     = 20
	maxTag      = 40
)

// topicName is what ntfy accepts as a topic.
var topicName = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	if c.Server != "" {
		if msg := checkURL(c.Server, true); msg != "" {
			fields["server"] = msg
		}
	}
	switch {
	case strings.TrimSpace(c.Topic) == "":
		fields["topic"] = "Enter a topic."
	case !topicName.MatchString(c.Topic):
		fields["topic"] = "Use at most 64 letters, digits, - and _."
	}
	for key, msg := range checkAuth(c) {
		fields[key] = msg
	}
	if msg := checkPriority(c.DownPriority); msg != "" {
		fields["down_priority"] = msg
	}
	if msg := checkPriority(c.UpPriority); msg != "" {
		fields["up_priority"] = msg
	}
	if msg := checkTags(c.Tags); msg != "" {
		fields["tags"] = msg
	}
	if c.Click != "" {
		if msg := checkURL(c.Click, false); msg != "" {
			fields["click"] = msg
		}
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// checkURL checks an http:// or https:// address. A server's address is
// the base of the requests, so it can't have a query or fragment.
func checkURL(raw string, server bool) string {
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
		return "Credentials in the URL would be stored in plain text; use the token or the username and password."
	case server && (u.RawQuery != "" || u.Fragment != "" || u.ForceQuery):
		return "Remove everything after the ? or # from the URL."
	}
	return ""
}

// checkAuth checks the token, username and password: a token, or a
// username with a password, or neither.
func checkAuth(c Config) check.FieldErrors {
	fields := check.FieldErrors{}
	switch {
	case utf8.RuneCountInString(c.Token) > maxSecret:
		fields["token"] = fmt.Sprintf("Use at most %d characters.", maxSecret)
	case strings.ContainsFunc(c.Token, notVisible):
		fields["token"] = "Enter the token without spaces."
	case c.Token != "" && (c.Username != "" || c.Password != ""):
		fields["token"] = "Use a token or a username and password, not both."
	}
	switch {
	case utf8.RuneCountInString(c.Username) > maxUsername:
		fields["username"] = fmt.Sprintf("Use at most %d characters.", maxUsername)
	case strings.Contains(c.Username, ":") || strings.ContainsFunc(c.Username, unicode.IsControl):
		fields["username"] = "Use a username without colons."
	case c.Username == "" && c.Password != "":
		fields["username"] = "Enter the username."
	}
	switch {
	case utf8.RuneCountInString(c.Password) > maxSecret:
		fields["password"] = fmt.Sprintf("Use at most %d characters.", maxSecret)
	case c.Username != "" && c.Password == "":
		fields["password"] = "Enter the password."
	}
	return fields
}

// notVisible reports whether r has no place in a token.
func notVisible(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

func checkPriority(p *int) string {
	if p != nil && (*p < minPriority || *p > maxPriority) {
		return fmt.Sprintf("Use %d (min) to %d (max).", minPriority, maxPriority)
	}
	return ""
}

func checkTags(tags []string) string {
	if len(tags) > maxTags {
		return fmt.Sprintf("Use at most %d tags.", maxTags)
	}
	for _, tag := range tags {
		switch {
		case strings.TrimSpace(tag) == "":
			return "Remove the empty tag."
		case utf8.RuneCountInString(tag) > maxTag:
			return fmt.Sprintf("Keep each tag to %d characters.", maxTag)
		case strings.ContainsFunc(tag, unicode.IsControl):
			return "Use tags without control characters."
		}
	}
	return ""
}
