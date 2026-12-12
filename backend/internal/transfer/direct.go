package transfer

// A direct transfer moves a master to a new server without a file: the old
// master's admin makes a one-time transfer code, and the new server's setup
// wizard pulls the export from the old one with it.
//
// The new server connects out to the old one, so only the old one needs to
// be reachable, as with agents. The code holds the old master's URL and a
// random secret. The secret is the bearer token of the old master's
// /api/transfer routes, and the passphrase of the export it streams, so the
// stream is encrypted end to end on top of HTTPS.
//
//	old master (send.go)                 new server (pull.go)
//	POST /api/admin/transfer/code  ──►   admin pastes the code
//	GET  /api/transfer             ◄──   POST /api/setup/transfer/connect
//	GET  /api/transfer/stream      ◄──   POST /api/setup/transfer/start
//	     (enters move mode)              receive, Verify, Restore
//	POST /api/transfer/report      ◄──   success or failure

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

// CodeTTL is how long a transfer code works.
const CodeTTL = time.Hour

// codePrefix starts every transfer code, and names its version.
const codePrefix = "ST1."

// secretBytes is the length of a code's secret.
const secretBytes = 32

// ErrCodeInvalid means a pasted text isn't a transfer code.
var ErrCodeInvalid = errors.New("this is not a Statusly transfer code")

// ErrInsecureURL means a transfer would run over plain HTTP.
var ErrInsecureURL = errors.New("a transfer needs HTTPS, unless both servers run on localhost")

// Code is a transfer code: where the old master is, and the secret that
// opens its transfer routes.
type Code struct {
	URL    string `json:"u"`
	Secret string `json:"s"`
}

// newCode returns a code for the master at publicURL with a new secret.
func newCode(publicURL string) (Code, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return Code{}, err
	}
	return Code{URL: strings.TrimRight(publicURL, "/"), Secret: base64.RawURLEncoding.EncodeToString(b)}, nil
}

// String is the code as the admin copies it.
func (c Code) String() string {
	b, _ := json.Marshal(c) //nolint:gosec // the code is meant to carry its secret: the admin pastes it into the new server
	return codePrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseCode reads a pasted transfer code. Spaces and line breaks, which
// copying can add, are ignored.
func ParseCode(s string) (Code, error) {
	s = strings.Join(strings.Fields(s), "")
	rest, ok := strings.CutPrefix(s, codePrefix)
	if !ok {
		return Code{}, ErrCodeInvalid
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return Code{}, ErrCodeInvalid
	}
	var c Code
	if err := json.Unmarshal(b, &c); err != nil {
		return Code{}, ErrCodeInvalid
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Code{}, ErrCodeInvalid
	}
	if raw, err := base64.RawURLEncoding.DecodeString(c.Secret); err != nil || len(raw) != secretBytes {
		return Code{}, ErrCodeInvalid
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}

// checkURLs refuses a transfer from oldURL to newURL over plain HTTP,
// unless both run on localhost, such as two dev stacks.
func checkURLs(oldURL, newURL string) error {
	o, err := url.Parse(oldURL)
	if err != nil {
		return ErrCodeInvalid
	}
	if o.Scheme == "https" {
		return nil
	}
	n, err := url.Parse(newURL)
	if err != nil || n.Host == "" {
		return ErrInsecureURL
	}
	if isLocalhost(o.Hostname()) && isLocalhost(n.Hostname()) {
		return nil
	}
	return ErrInsecureURL
}

// isLocalhost reports whether host names this machine.
func isLocalhost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// SourceInfo is what the old master says about itself before a transfer,
// for the new server's admin to confirm.
type SourceInfo struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	Version       string `json:"version"`
	SchemaVersion int64  `json:"schema_version"`
	InstanceID    string `json:"instance_id"`
	// DatabaseBytes is the size of the old master's database. The export
	// is about as big, or smaller.
	DatabaseBytes int64 `json:"database_bytes"`
}

// report is what the new server tells the old master after the restore.
type report struct {
	OK     bool   `json:"ok"`
	NewURL string `json:"new_url"`
	Error  string `json:"error,omitempty"`
}
