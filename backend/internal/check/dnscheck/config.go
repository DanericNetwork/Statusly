package dnscheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Record types.
const (
	TypeA     = "A"
	TypeAAAA  = "AAAA"
	TypeCNAME = "CNAME"
	TypeMX    = "MX"
	TypeTXT   = "TXT"
	TypeNS    = "NS"
	TypeSRV   = "SRV"
)

// RecordTypes are the record types a monitor can ask for.
var RecordTypes = []string{TypeA, TypeAAAA, TypeCNAME, TypeMX, TypeTXT, TypeNS, TypeSRV}

// Config is a dns monitor's config. Only hostname is required.
type Config struct {
	Hostname string `json:"hostname"`
	// RecordType is one of RecordTypes, TypeA by default.
	RecordType string `json:"record_type"`
	// Resolver is the DNS server to ask, as "IP" or "IP:port" (port 53 by
	// default). Empty means the system's resolver.
	Resolver string `json:"resolver"`
	// Expected, when set, must equal one of the records: an address for A
	// and AAAA, a host name for CNAME, MX, NS and SRV (the target), the
	// whole text for TXT.
	Expected string `json:"expected"`

	// name is Hostname as a rooted name, so no search domain is tried.
	name     string
	resolver netip.AddrPort
	// expected is Expected in the form of record.key, "" without one.
	expected string
}

// Limits on a config.
const (
	maxName     = 253
	maxLabel    = 63
	maxExpected = 1000
	defaultPort = 53
)

// parse decodes and checks a config and fills in the defaults. A problem
// with one setting is a check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, decodeError(err)
	}

	fields := check.FieldErrors{}
	c.Hostname = strings.TrimSpace(c.Hostname)
	c.RecordType = strings.ToUpper(strings.TrimSpace(c.RecordType))
	if c.RecordType == "" {
		c.RecordType = TypeA
	}
	c.Resolver = strings.TrimSpace(c.Resolver)

	if msg := checkName(c.Hostname); msg != "" {
		fields["hostname"] = msg
	} else {
		c.name = strings.TrimSuffix(c.Hostname, ".") + "."
	}
	if !slices.Contains(RecordTypes, c.RecordType) {
		fields["record_type"] = "Use one of " + strings.Join(RecordTypes, ", ") + "."
	}
	if c.Resolver != "" {
		var ok bool
		if c.resolver, ok = parseResolver(c.Resolver); !ok {
			fields["resolver"] = "Enter an IP address with an optional port, such as 1.1.1.1 or 1.1.1.1:53. Leave it empty for the system's resolver."
		}
	}
	if c.Expected != "" && fields["record_type"] == "" {
		var msg string
		if c.expected, msg = expectedKey(c.RecordType, c.Expected); msg != "" {
			fields["expected"] = msg
		}
	}

	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// decodeError turns a JSON decoding error into a field error where it can.
// Every setting is text, so a wrong type always needs text.
func decodeError(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return check.FieldErrors{typeErr.Field: "Use text."}
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("unknown setting %s", name)
	}
	return fmt.Errorf("check the settings: %w", err)
}

// checkName says what is wrong with a domain name, or "". A trailing dot is
// allowed; labels may hold underscores, as in _sip._tcp.example.com.
func checkName(name string) string {
	if name == "" {
		return "Enter a domain name."
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return "Enter a domain name, not an IP address."
	}
	name = strings.TrimSuffix(name, ".")
	if len(name) > maxName {
		return fmt.Sprintf("Use at most %d characters.", maxName)
	}
	for label := range strings.SplitSeq(name, ".") {
		if !validLabel(label) {
			return "Enter a domain name, such as example.com."
		}
	}
	return ""
}

// labelChars are the characters of a label: letters, digits, hyphens, and
// underscores, which service names such as _dmarc use.
const labelChars = "-_0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func validLabel(label string) bool {
	return label != "" && len(label) <= maxLabel && label[0] != '-' && label[len(label)-1] != '-' &&
		strings.Trim(label, labelChars) == ""
}

// parseResolver reads "IP", "IP:port" or "[IPv6]:port".
func parseResolver(s string) (netip.AddrPort, bool) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap, ap.Port() != 0
	}
	addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"))
	if err != nil {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(addr, defaultPort), true
}

// expectedKey checks an expected value for the record type and returns it
// in the form records are compared in, or what is wrong with it.
func expectedKey(recordType, expected string) (key, problem string) {
	switch recordType {
	case TypeA, TypeAAAA:
		addr, err := netip.ParseAddr(strings.TrimSpace(expected))
		switch {
		case recordType == TypeA && (err != nil || !addr.Is4()):
			return "", "Enter an IPv4 address, such as 192.0.2.1."
		case recordType == TypeAAAA && (err != nil || !addr.Is6() || addr.Is4In6() || addr.Zone() != ""):
			return "", "Enter an IPv6 address, such as 2001:db8::1."
		}
		return addr.String(), ""
	case TypeTXT:
		if utf8.RuneCountInString(expected) > maxExpected {
			return "", fmt.Sprintf("Use at most %d characters.", maxExpected)
		}
		return expected, ""
	default:
		name := strings.TrimSpace(expected)
		if checkName(name) != "" {
			return "", "Enter a host name, such as mail.example.com."
		}
		return nameKey(name), ""
	}
}

// record is one answer: shown is how a message shows it, key what an
// expected value is compared with.
type record struct {
	shown string
	key   string
}

// nameKey is a host name as it is compared: lower case, without the root
// dot. DNS names are case-insensitive.
func nameKey(name string) string {
	return strings.ToLower(trimDot(name))
}

// trimDot drops the root dot of a name, but leaves the root itself, as in
// a null MX record.
func trimDot(name string) string {
	if len(name) > 1 {
		return strings.TrimSuffix(name, ".")
	}
	return name
}

func nameRecord(name string) record {
	return record{shown: trimDot(name), key: nameKey(name)}
}

func addrRecord(addr netip.Addr) record {
	s := addr.Unmap().String()
	return record{shown: s, key: s}
}

func txtRecord(text string) record {
	return record{shown: strconv.Quote(text), key: text}
}
