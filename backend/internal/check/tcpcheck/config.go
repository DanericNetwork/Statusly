package tcpcheck

import (
	"encoding/json"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a tcp monitor's config. Both settings are required; the
// monitor's timeout_seconds bounds the connect.
type Config struct {
	// Host is a host name or an IP address, without a port. An IPv6
	// address may be in brackets.
	Host string `json:"host"`
	Port int    `json:"port"`
}

// maxHost is the longest DNS name.
const maxHost = 253

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	c.Host = strings.TrimSpace(c.Host)
	if inner, ok := strings.CutPrefix(c.Host, "["); ok {
		if inner, ok = strings.CutSuffix(inner, "]"); ok {
			c.Host = inner
		}
	}

	fields := check.FieldErrors{}
	if msg := checkHost(c.Host); msg != "" {
		fields["host"] = msg
	}
	if c.Port < 1 || c.Port > 65535 {
		fields["port"] = "Enter a port from 1 to 65535."
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// address is the host and port to dial.
func (c Config) address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// checkHost says what is wrong with a host, or "".
func checkHost(host string) string {
	switch {
	case host == "":
		return "Enter a host name or IP address."
	case strings.Contains(host, "/"):
		return "Enter only the host, without http:// or a path."
	case len(host) > maxHost:
		return "Use at most " + strconv.Itoa(maxHost) + " characters."
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	if _, port, err := net.SplitHostPort(host); err == nil && port != "" {
		return "Put the port in the port setting, not in the host."
	}
	if !validName(host) {
		return "Enter a host name, such as db.example.com, or an IP address."
	}
	return ""
}

// validName reports whether s is a DNS name: dot-separated labels of 1 to
// 63 letters, digits, hyphens and underscores (as in _service names), none
// starting or ending with a hyphen. A trailing dot is allowed.
func validName(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' ||
			strings.Trim(label, labelChars) != "" {
			return false
		}
	}
	return true
}

const labelChars = "-_0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
