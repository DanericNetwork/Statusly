package email

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is an email channel's config: the addresses every alert goes to.
type Config struct {
	To []string `json:"to"`
}

// Limits on a config. Every address is in the To header of one mail, so the
// list stays short.
const (
	maxRecipients = 20
	// maxAddress is the longest address SMTP allows (RFC 5321).
	maxAddress = 254
)

// parse decodes and checks a config. A problem with the list is a
// check.FieldErrors under "to".
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	if msg := checkRecipients(c.To); msg != "" {
		return c, check.FieldErrors{"to": msg}
	}
	return c, nil
}

func checkRecipients(to []string) string {
	switch {
	case len(to) == 0:
		return "Enter at least one email address."
	case len(to) > maxRecipients:
		return fmt.Sprintf("Use at most %d addresses.", maxRecipients)
	}
	seen := make(map[string]bool, len(to))
	for _, addr := range to {
		if !validAddress(addr) {
			return fmt.Sprintf("%q is not an email address. Enter bare addresses, such as ops@example.com.", addr)
		}
		// The domain is case-insensitive and almost every mailbox is too,
		// so these would get the same mail twice.
		key := strings.ToLower(addr)
		if seen[key] {
			return fmt.Sprintf("%s is in the list twice.", addr)
		}
		seen[key] = true
	}
	return ""
}

// validAddress accepts a bare address such as ops@example.com, without a
// display name or spaces around it.
func validAddress(addr string) bool {
	if len(addr) > maxAddress {
		return false
	}
	a, err := mail.ParseAddress(addr)
	return err == nil && a.Address == addr
}
