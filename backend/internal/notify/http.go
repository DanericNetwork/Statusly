package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// The helpers below are shared by the channel types that send over HTTP.

const (
	// MaxResponse is how much of an answer a channel type reads; only a
	// snippet of it ends up in an error.
	MaxResponse = 4 << 10
	maxSnippet  = 100
)

// HTTPClient returns a client for one channel type. timeout bounds the
// TLS handshake and the wait for the answer's headers; the caller bounds
// the whole request with its context. Redirects are not followed: a
// redirect is the answer, and fails, so a message never goes to a URL
// nobody configured.
func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          10,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: timeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ReadAnswer reads the start of an answer's body, up to MaxResponse.
func ReadAnswer(res *http.Response) []byte {
	body, _ := io.ReadAll(io.LimitReader(res.Body, MaxResponse))
	return body
}

// StatusError names a failed answer, with the start of text when it is
// valid text, since receivers often say there what they didn't like:
// "status 500: database unavailable".
func StatusError(code int, text []byte) string {
	msg := "status " + strconv.Itoa(code)
	snippet := strings.Join(strings.Fields(string(text)), " ")
	if snippet == "" || !utf8.ValidString(snippet) {
		return msg
	}
	if utf8.RuneCountInString(snippet) > maxSnippet {
		snippet = string([]rune(snippet)[:maxSnippet-1]) + "…"
	}
	return fmt.Sprintf("%s: %s", msg, snippet)
}

// RequestError turns an error from sending a request within timeout into
// one short line, such as "connection refused".
func RequestError(ctx context.Context, err error, timeout time.Duration) string {
	if reason := check.TimeoutReason(ctx, err, timeout); reason != "" {
		return reason
	}
	if reason := check.NetReason(err); reason != "" {
		return reason
	}
	// A *url.Error repeats the method and URL; the reason is enough.
	if inner := errors.Unwrap(err); inner != nil {
		err = inner
	}
	return err.Error()
}

// RetryAfterError is a failed send whose receiver said when to try again,
// such as a rate limit. The outbox waits at least After before the next
// try.
type RetryAfterError struct {
	After time.Duration
	Err   error
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }
func (e *RetryAfterError) Unwrap() error { return e.Err }
