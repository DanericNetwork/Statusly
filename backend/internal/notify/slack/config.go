package slack

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a Slack channel's config.
type Config struct {
	// URL is the incoming webhook's URL. Anyone who has it can post to the
	// channel, so it is a secret: stored encrypted, never returned.
	URL string `json:"url"`
}

// maxURL limits the URL's length.
const maxURL = 2048

// hosts are the hosts Slack serves incoming webhooks on (GovSlack's too).
// Only these are allowed, so a channel can't post its messages anywhere
// else.
var hosts = map[string]bool{
	"hooks.slack.com":     true,
	"hooks.slack-gov.com": true,
}

// webhookPath is the path of an incoming webhook's URL:
// /services/<workspace>/<webhook>/<token>.
var webhookPath = regexp.MustCompile(`^/services/[A-Z0-9]+/[A-Z0-9]+/[A-Za-z0-9]+$`)

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	if msg := checkURL(c.URL); msg != "" {
		return c, check.FieldErrors{"url": msg}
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
	if err != nil || u.Scheme != "https" || !hosts[u.Host] || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || !webhookPath.MatchString(u.Path) {
		return "Enter a Slack webhook URL, such as https://hooks.slack.com/services/…"
	}
	return ""
}
