package discord

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a Discord channel's config. Only url is required.
type Config struct {
	// URL is the webhook's URL. It holds the webhook's token, so it is a
	// secret: stored encrypted, never returned.
	URL string `json:"url"`
	// Username replaces the webhook's own name on the messages.
	Username string `json:"username"`
	// Mention is "@here" or a role id, mentioned above every message.
	Mention string `json:"mention"`
}

// Here is the Mention that notifies everyone online in the channel.
const Here = "@here"

// Limits on a config. Discord allows a webhook name of 80 characters.
const (
	maxURL      = 2048
	maxUsername = 80
)

// hosts are the hosts Discord serves webhooks on. Only these are allowed,
// so a channel can't post its messages anywhere else.
var hosts = map[string]bool{
	"discord.com":        true,
	"discordapp.com":     true,
	"ptb.discord.com":    true,
	"canary.discord.com": true,
}

var (
	// webhookPath is the path of a webhook URL, with an optional API
	// version: /api/webhooks/<id>/<token>.
	webhookPath = regexp.MustCompile(`^/api(/v[0-9]+)?/webhooks/[0-9]+/[A-Za-z0-9_-]+$`)
	// snowflake is a Discord id, such as a role's or a thread's.
	snowflake = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	if msg := checkURL(c.URL); msg != "" {
		fields["url"] = msg
	}
	if msg := checkUsername(c.Username); msg != "" {
		fields["username"] = msg
	}
	if c.Mention != "" && c.Mention != Here && !snowflake.MatchString(c.Mention) {
		fields["mention"] = "Enter @here or a role ID."
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// checkURL checks a webhook URL. Its messages never repeat the URL, which
// holds the webhook's token.
func checkURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "Enter the webhook URL."
	}
	if len(raw) > maxURL {
		return fmt.Sprintf("Use at most %d characters.", maxURL)
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil, u.Scheme != "https", !hosts[u.Host], u.User != nil, u.Fragment != "",
		!webhookPath.MatchString(u.Path):
		return "Enter a Discord webhook URL, such as https://discord.com/api/webhooks/…"
	}
	// A webhook in a forum channel posts in a thread, named by thread_id.
	q, err := url.ParseQuery(u.RawQuery)
	for key, values := range q {
		if key != "thread_id" || len(values) != 1 || !snowflake.MatchString(values[0]) {
			err = fmt.Errorf("query %q", key)
		}
	}
	if err != nil {
		return "Remove everything after the ? from the URL, except a thread_id."
	}
	return ""
}

// checkUsername checks a name the way Discord does, so a bad one fails
// when it is saved rather than at the first alert.
func checkUsername(name string) string {
	if name == "" {
		return ""
	}
	if strings.TrimSpace(name) != name {
		return "Remove the spaces around the name."
	}
	if utf8.RuneCountInString(name) > maxUsername {
		return fmt.Sprintf("Use at most %d characters.", maxUsername)
	}
	lower := strings.ToLower(name)
	if strings.Contains(lower, "discord") || strings.Contains(lower, "clyde") {
		return `Discord doesn't allow "discord" or "clyde" in the name.`
	}
	return ""
}
