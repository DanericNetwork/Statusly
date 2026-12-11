package check

import (
	"fmt"
	"net/http"
	"strings"
)

// Limits on configured request headers, so one config stays small.
const (
	MaxHeaders     = 50
	MaxHeaderValue = 4096
)

// Headers checks request headers set in a config and says what is
// wrong with them, or "". Monitors and notification channels share it so
// both accept the same headers.
func Headers(h map[string]string) string {
	if len(h) > MaxHeaders {
		return fmt.Sprintf("Use at most %d headers.", MaxHeaders)
	}
	seen := map[string]bool{}
	for name, value := range h {
		canon := http.CanonicalHeaderKey(name)
		switch {
		case !ValidHeaderName(name):
			return fmt.Sprintf("%q is not a valid header name.", name)
		case seen[canon]:
			return fmt.Sprintf("Set the %s header once.", canon)
		case len(value) > MaxHeaderValue:
			return fmt.Sprintf("Keep the %s header under %d characters.", canon, MaxHeaderValue)
		case strings.ContainsAny(value, "\r\n\x00"):
			return fmt.Sprintf("The %s header can't hold line breaks.", canon)
		}
		seen[canon] = true
	}
	return ""
}

// nameChars are the characters of an RFC 9110 token, such as a header name.
const nameChars = "!#$%&'*+-.^_`|~0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// ValidHeaderName reports whether name is an RFC 9110 token.
func ValidHeaderName(name string) bool {
	return name != "" && strings.Trim(name, nameChars) == ""
}
