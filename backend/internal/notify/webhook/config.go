package webhook

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a webhook channel's config. Only url is required.
type Config struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	// Secret signs the body. It is a secret: stored encrypted, never
	// returned.
	Secret string `json:"secret"`
}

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
	if msg := checkURL(c.URL); msg != "" {
		fields["url"] = msg
	}
	if msg := check.Headers(c.Headers); msg != "" {
		fields["headers"] = msg
	}
	if utf8.RuneCountInString(c.Secret) > maxSecret {
		fields["secret"] = fmt.Sprintf("Use at most %d characters.", maxSecret)
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

func checkURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "Enter a URL."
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
		return "Credentials in the URL would be stored in plain text; use a header or the signing secret."
	}
	return ""
}
