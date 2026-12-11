package httpcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is an http monitor's config. Only url is required.
type Config struct {
	URL string `json:"url"`
	// Method defaults to GET.
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	// FollowRedirects defaults to true, up to MaxRedirects. Without it, a
	// redirect is the answer, and its status code is checked.
	FollowRedirects *bool `json:"follow_redirects"`
	// AcceptedStatuses are codes ("204") and ranges ("200-299"), which is
	// also the default.
	AcceptedStatuses []string       `json:"accepted_statuses"`
	IgnoreTLSErrors  bool           `json:"ignore_tls_errors"`
	BasicAuth        *BasicAuth     `json:"basic_auth"`
	Keyword          *Keyword       `json:"keyword"`
	JSON             *JSONAssertion `json:"json"`

	accepted []statusRange
}

// BasicAuth signs the request in. The password is a secret: stored
// encrypted, never returned.
type BasicAuth struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Keyword asserts that Value is in the first MaxBody bytes of the body, or
// with Absent, that it isn't. The match is case-sensitive.
type Keyword struct {
	Value  string `json:"value"`
	Absent bool   `json:"absent"`
}

// JSON assertion operators.
const (
	OpEquals   = "equals"
	OpContains = "contains"
)

// JSONAssertion asserts a value in a JSON body. Path is dot-separated keys
// with array indexes as "[0]" or ".0", such as "data.items[0].status"; a
// leading "$." is allowed, and "$" alone is the whole body. Values compare
// as text, numbers as numbers.
type JSONAssertion struct {
	Path string `json:"path"`
	// Op is OpEquals (the default) or OpContains: a string holds Value, or
	// an array has an element equal to it.
	Op    string `json:"op"`
	Value string `json:"value"`

	steps []string
}

// Limits on a config, so one monitor stays small.
const (
	maxURL         = 2048
	maxHeaders     = 50
	maxHeaderValue = 4096
	maxRequestBody = 64 << 10
	maxAssertValue = 1000
)

var methods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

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
	c.Method = strings.ToUpper(strings.TrimSpace(c.Method))
	if c.Method == "" {
		c.Method = http.MethodGet
	}
	if c.FollowRedirects == nil {
		follow := true
		c.FollowRedirects = &follow
	}
	if c.AcceptedStatuses == nil {
		c.AcceptedStatuses = []string{"200-299"}
	}

	if msg := checkURL(c.URL); msg != "" {
		fields["url"] = msg
	}
	if !slices.Contains(methods, c.Method) {
		fields["method"] = "Use one of " + strings.Join(methods, ", ") + "."
	}
	if msg := checkHeaders(c.Headers); msg != "" {
		fields["headers"] = msg
	}
	if len(c.Body) > maxRequestBody {
		fields["body"] = fmt.Sprintf("Keep the body under %d KB.", maxRequestBody>>10)
	}
	if len(c.AcceptedStatuses) == 0 {
		fields["accepted_statuses"] = "Accept at least one status code."
	}
	for _, s := range c.AcceptedStatuses {
		r, ok := parseStatusRange(s)
		if !ok {
			fields["accepted_statuses"] = fmt.Sprintf("%q is not a status code (100 to 599) or a range such as 200-299.", s)
			break
		}
		c.accepted = append(c.accepted, r)
	}

	hasBody := c.Method != http.MethodHead
	if kw := c.Keyword; kw != nil {
		switch {
		case kw.Value == "":
			fields["keyword.value"] = "Enter a keyword."
		case utf8.RuneCountInString(kw.Value) > maxAssertValue:
			fields["keyword.value"] = fmt.Sprintf("Use at most %d characters.", maxAssertValue)
		case !hasBody:
			fields["keyword.value"] = "A HEAD answer has no body to search."
		}
	}
	if j := c.JSON; j != nil {
		var msg string
		if j.steps, msg = parsePath(j.Path); msg != "" {
			fields["json.path"] = msg
		} else if !hasBody {
			fields["json.path"] = "A HEAD answer has no body to check."
		}
		if j.Op == "" {
			j.Op = OpEquals
		}
		if j.Op != OpEquals && j.Op != OpContains {
			fields["json.op"] = "Use equals or contains."
		}
		if utf8.RuneCountInString(j.Value) > maxAssertValue {
			fields["json.value"] = fmt.Sprintf("Use at most %d characters.", maxAssertValue)
		}
	}

	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// decodeError turns a JSON decoding error into a field error where it can.
func decodeError(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return check.FieldErrors{typeErr.Field: "Use " + kindName(typeErr.Type) + "."}
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("unknown setting %s", name)
	}
	return fmt.Errorf("check the settings: %w", err)
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Slice:
		return "a list"
	default:
		return "an object"
	}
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
		// Credentials in the URL would be stored in plain text.
		return "Put the user name and password under basic auth, not in the URL."
	}
	return ""
}

func checkHeaders(h map[string]string) string {
	if len(h) > maxHeaders {
		return fmt.Sprintf("Use at most %d headers.", maxHeaders)
	}
	seen := map[string]bool{}
	for name, value := range h {
		canon := http.CanonicalHeaderKey(name)
		switch {
		case !validHeaderName(name):
			return fmt.Sprintf("%q is not a valid header name.", name)
		case seen[canon]:
			return fmt.Sprintf("Set the %s header once.", canon)
		case len(value) > maxHeaderValue:
			return fmt.Sprintf("Keep the %s header under %d characters.", canon, maxHeaderValue)
		case strings.ContainsAny(value, "\r\n\x00"):
			return fmt.Sprintf("The %s header can't hold line breaks.", canon)
		}
		seen[canon] = true
	}
	return ""
}

// nameChars are the characters of an RFC 9110 token, such as a header name.
const nameChars = "!#$%&'*+-.^_`|~0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

// validHeaderName reports whether name is an RFC 9110 token.
func validHeaderName(name string) bool {
	return name != "" && strings.Trim(name, nameChars) == ""
}

type statusRange struct{ lo, hi int }

// parseStatusRange reads "204" or "200-299".
func parseStatusRange(s string) (statusRange, bool) {
	lo, hi, isRange := strings.Cut(strings.TrimSpace(s), "-")
	if !isRange {
		hi = lo
	}
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if err1 != nil || err2 != nil || a < 100 || b > 599 || a > b {
		return statusRange{}, false
	}
	return statusRange{a, b}, true
}

func (c Config) accepts(code int) bool {
	for _, r := range c.accepted {
		if code >= r.lo && code <= r.hi {
			return true
		}
	}
	return false
}

// parsePath splits a JSON path into keys and array indexes, or says what is
// wrong with it.
func parsePath(p string) (steps []string, problem string) {
	p = strings.TrimSpace(p)
	if p == "" {
		return nil, "Enter a path, such as data.status."
	}
	if p == "$" {
		return nil, ""
	}
	p = strings.TrimPrefix(p, "$.")
	for part := range strings.SplitSeq(p, ".") {
		name, rest := part, ""
		if i := strings.IndexByte(part, '['); i >= 0 {
			name, rest = part[:i], part[i:]
		}
		if name == "" && rest == "" {
			return nil, "Remove the empty step between two dots."
		}
		if name != "" {
			steps = append(steps, name)
		}
		for rest != "" {
			end := strings.IndexByte(rest, ']')
			if rest[0] != '[' || end < 0 {
				return nil, fmt.Sprintf("Write an array index as [0], not %q.", rest)
			}
			if _, err := strconv.ParseUint(rest[1:end], 10, 31); err != nil {
				return nil, fmt.Sprintf("Write an array index as [0], not %q.", rest[:end+1])
			}
			steps = append(steps, rest[1:end])
			rest = rest[end+1:]
		}
	}
	return steps, ""
}

// assert checks the JSON body and returns why it fails, or "".
func (j *JSONAssertion) assert(body []byte, truncated bool) string {
	if truncated {
		return fmt.Sprintf("body is over %d MB, too large for the JSON check", MaxBody>>20)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil || dec.More() {
		return "body is not JSON"
	}
	v, ok := lookup(doc, j.steps)
	if !ok {
		return fmt.Sprintf("JSON path %q not found", j.Path)
	}
	if j.Op == OpContains {
		if contains(v, j.Value) {
			return ""
		}
		return fmt.Sprintf("JSON path %q doesn't contain %q", j.Path, j.Value)
	}
	if equal(v, j.Value) {
		return ""
	}
	return fmt.Sprintf("JSON path %q is %s, not %q", j.Path, preview(v), j.Value)
}

func lookup(v any, steps []string) (any, bool) {
	for _, s := range steps {
		switch cur := v.(type) {
		case map[string]any:
			next, ok := cur[s]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(cur) {
				return nil, false
			}
			v = cur[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// text is a JSON value as the text it is compared with: a string as is,
// anything else as its JSON.
func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

// equal compares v with want as text, and a number as a number, so 1.0
// equals "1".
func equal(v any, want string) bool {
	if n, ok := v.(json.Number); ok {
		got, err1 := n.Float64()
		w, err2 := strconv.ParseFloat(strings.TrimSpace(want), 64)
		if err1 == nil && err2 == nil {
			return got == w
		}
	}
	return text(v) == want
}

// contains reports whether an array has an element equal to want, or the
// text of anything else holds want.
func contains(v any, want string) bool {
	if arr, ok := v.([]any); ok {
		return slices.ContainsFunc(arr, func(e any) bool { return equal(e, want) })
	}
	return strings.Contains(text(v), want)
}

// preview is v as JSON, cut short for a one-line message.
func preview(v any) string {
	raw, _ := json.Marshal(v)
	s := string(raw)
	if utf8.RuneCountInString(s) > 60 {
		s = string([]rune(s)[:59]) + "…"
	}
	return s
}
