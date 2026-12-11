// Package httpcheck is the "http" monitor type, the main one: is a website
// or API up and answering what we expect. It requests a URL and checks the
// answer's status code and, when asked, a keyword in the body or a value in
// a JSON body. Every failure comes back as one short line, such as
// "status 503" or "TLS: certificate expired".
package httpcheck

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the monitor type name the checker is registered under.
const Type = "http"

const (
	// MaxRedirects is how many redirects a check follows at most.
	MaxRedirects = 10
	// MaxBody is how much of the body the keyword and JSON assertions read.
	MaxBody = 1 << 20
)

// Checker checks HTTP(S) URLs. It is safe for concurrent use.
type Checker struct {
	userAgent string
	// One transport per TLS mode. Keep-alives are off, so every check
	// opens a new connection and sees DNS, connect and TLS problems as
	// they are now, not as they were when a pooled connection was made.
	verified *http.Transport
	insecure *http.Transport
}

// New returns the checker. version goes into the User-Agent.
func New(version string) *Checker {
	return newChecker(version, nil)
}

// newChecker lets tests trust their own certificates; nil roots means the
// system's.
func newChecker(version string, roots *x509.CertPool) *Checker {
	return &Checker{
		userAgent: "Statusly/" + version,
		verified:  newTransport(roots, false),
		insecure:  newTransport(roots, true),
	}
}

func newTransport(roots *x509.CertPool, insecure bool) *http.Transport {
	// No dial, TLS or header timeouts of its own: the monitor's timeout,
	// through the request's context, bounds the whole check.
	dialer := &net.Dialer{KeepAlive: -1}
	return &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: dialer.DialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    roots,
			// The monitor asked for it: some targets use self-signed
			// certificates on purpose.
			InsecureSkipVerify: insecure, //nolint:gosec // opt-in per monitor
		},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: true,
	}
}

// Secrets names the config settings stored encrypted.
func (*Checker) Secrets() []string { return []string{"basic_auth.password"} }

// Validate checks a config; see Config for the settings.
func (*Checker) Validate(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Check requests the URL once and checks the answer. ctx's deadline is the
// monitor's timeout and bounds the whole check, redirects and body included.
func (c *Checker) Check(ctx context.Context, raw json.RawMessage) check.Result {
	cfg, err := parse(raw)
	if err != nil {
		return down(err.Error())
	}
	start := time.Now()
	var limit time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		limit = deadline.Sub(start)
	}

	req, err := c.request(ctx, cfg)
	if err != nil {
		return down(err.Error())
	}
	transport := c.verified
	if cfg.IgnoreTLSErrors {
		transport = c.insecure
	}
	client := &http.Client{Transport: transport, CheckRedirect: redirectPolicy(*cfg.FollowRedirects)}
	res, err := client.Do(req)
	if err != nil {
		return down(describe(ctx, err, limit))
	}
	defer res.Body.Close()

	var body []byte
	truncated := false
	if cfg.Keyword != nil || cfg.JSON != nil {
		body, err = io.ReadAll(io.LimitReader(res.Body, MaxBody+1))
		if err != nil {
			return down(describe(ctx, err, limit) + " while reading the body")
		}
		if len(body) > MaxBody {
			body, truncated = body[:MaxBody], true
		}
	}
	latency := time.Since(start)

	failed := func(msg string) check.Result {
		return check.Result{Status: check.Down, Latency: latency, Message: msg}
	}
	if !cfg.accepts(res.StatusCode) {
		return failed("status " + strconv.Itoa(res.StatusCode))
	}
	if kw := cfg.Keyword; kw != nil {
		switch found := bytes.Contains(body, []byte(kw.Value)); {
		case found && kw.Absent:
			return failed(fmt.Sprintf("keyword %q found", kw.Value))
		case !found && !kw.Absent:
			return failed(fmt.Sprintf("keyword %q not found", kw.Value))
		}
	}
	if cfg.JSON != nil {
		if msg := cfg.JSON.assert(body, truncated); msg != "" {
			return failed(msg)
		}
	}
	return check.Result{Status: check.Up, Latency: latency, Message: "status " + strconv.Itoa(res.StatusCode)}
}

func down(msg string) check.Result { return check.Result{Status: check.Down, Message: msg} }

// request builds the request for cfg. A configured User-Agent header
// replaces Statusly's; a Host header sets the host asked for.
func (c *Checker) request(ctx context.Context, cfg Config) (*http.Request, error) {
	var body io.Reader
	if cfg.Body != "" {
		body = strings.NewReader(cfg.Body)
	}
	req, err := http.NewRequestWithContext(ctx, cfg.Method, cfg.URL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	for name, value := range cfg.Headers {
		if strings.EqualFold(name, "Host") {
			req.Host = value
			continue
		}
		req.Header.Set(name, value)
	}
	if a := cfg.BasicAuth; a != nil && (a.Username != "" || a.Password != "") {
		req.SetBasicAuth(a.Username, a.Password)
	}
	return req, nil
}

var errTooManyRedirects = fmt.Errorf("more than %d redirects", MaxRedirects)

// loopError is a redirect back to a request already made.
type loopError struct{ url string }

func (e *loopError) Error() string { return "redirect loop at " + e.url }

// redirectPolicy follows up to MaxRedirects redirects, and stops at the
// first one that repeats a request, so a loop fails at once with a clear
// message. Without follow, a redirect is the answer.
func redirectPolicy(follow bool) func(*http.Request, []*http.Request) error {
	if !follow {
		return func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return func(req *http.Request, via []*http.Request) error {
		for _, prev := range via {
			if prev.Method == req.Method && prev.URL.String() == req.URL.String() {
				return &loopError{url: req.URL.Redacted()}
			}
		}
		// via holds the first request too, so this allows MaxRedirects.
		if len(via) > MaxRedirects {
			return errTooManyRedirects
		}
		return nil
	}
}

// describe turns a request error into one short line.
func describe(ctx context.Context, err error, limit time.Duration) string {
	var loop *loopError
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &loop):
		return loop.Error()
	case errors.Is(err, errTooManyRedirects):
		return errTooManyRedirects.Error()
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		if limit <= 0 {
			return "timed out"
		}
		return "timed out after " + roundLimit(limit).String()
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	if reason := tlsReason(err); reason != "" {
		return "TLS: " + reason
	}
	switch {
	case errors.As(err, &dnsErr):
		if dnsErr.IsNotFound {
			return "DNS: no such host " + dnsErr.Name
		}
		return "DNS: " + dnsErr.Err
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset"
	case errors.Is(err, syscall.EHOSTUNREACH):
		return "host unreachable"
	case errors.Is(err, syscall.ENETUNREACH):
		return "network unreachable"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the server closed the connection without an answer"
	}
	// A *url.Error repeats the method and URL; the reason is enough.
	if inner := errors.Unwrap(err); inner != nil {
		err = inner
	}
	return err.Error()
}

// roundLimit rounds a timeout measured at the start of a check back to
// the configured value: whole seconds, or milliseconds below a second.
func roundLimit(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(time.Second)
	}
	return d.Round(time.Millisecond)
}

// tlsReason says what went wrong with TLS, or "" when err isn't about TLS.
func tlsReason(err error) string {
	var invalid x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var unknown x509.UnknownAuthorityError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	switch {
	case errors.As(err, &invalid):
		if invalid.Reason == x509.Expired {
			if invalid.Cert != nil && time.Now().Before(invalid.Cert.NotBefore) {
				return "certificate not valid yet"
			}
			return "certificate expired"
		}
		return strings.TrimPrefix(invalid.Error(), "x509: ")
	case errors.As(err, &hostErr):
		return "certificate is not valid for " + hostErr.Host
	case errors.As(err, &unknown):
		return "certificate signed by an unknown authority"
	case errors.As(err, &record), strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		// net/http reports a plain HTTP answer with an error of its own
		// that doesn't wrap the record error, so its text is all there is.
		return "the server didn't answer with TLS"
	case errors.As(err, &alert):
		return "handshake failed: " + strings.TrimPrefix(alert.Error(), "tls: ")
	}
	if _, after, ok := strings.Cut(err.Error(), "tls: "); ok {
		return after
	}
	return ""
}
