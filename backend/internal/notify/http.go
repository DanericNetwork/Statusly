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

// unknownWait is the wait after a 429 that doesn't say how long.
const unknownWait = time.Second

// RetryAfterHeader is the wait an answer's Retry-After header asks for,
// in seconds, or 0 when it names none.
func RetryAfterHeader(h http.Header) float64 {
	secs, err := strconv.ParseFloat(h.Get("Retry-After"), 64)
	if err != nil {
		return 0
	}
	return secs
}

// RetryWait turns a wait a receiver asked for, in seconds, into a
// duration: at least a millisecond, at most a day, and a second when secs
// is not a positive number.
func RetryWait(secs float64) time.Duration {
	if !(secs > 0) { // also NaN
		return unknownWait
	}
	d := time.Duration(min(secs, 86400) * float64(time.Second))
	return max(d.Round(time.Millisecond), time.Millisecond)
}

// RateLimit is how a channel type deals with a receiver's rate limit.
type RateLimit struct {
	// Tries is how many requests one send makes while the receiver keeps
	// answering 429.
	Tries int
	// MaxWait is the longest wait a send waits out itself. A longer one
	// fails the send, and the outbox tries again later.
	MaxWait time.Duration
}

// Do calls post, which makes one request and returns the wait a 429 asks
// for with its error, or a wait of 0 otherwise. A short wait is waited out
// and post called again; when the tries run out, or the wait doesn't fit,
// the error is a *RetryAfterError, so the outbox waits at least that long.
func (l RateLimit) Do(ctx context.Context, post func() (time.Duration, error)) error {
	for try := 1; ; try++ {
		wait, err := post()
		if wait == 0 {
			return err
		}
		if try >= l.Tries || !l.fits(ctx, wait) {
			return &RetryAfterError{After: wait, Err: err}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return &RetryAfterError{After: wait, Err: err}
		case <-t.C:
		}
	}
}

// fits reports whether a wait is short enough to wait out within ctx,
// with time left for the request after it.
func (l RateLimit) fits(ctx context.Context, wait time.Duration) bool {
	if wait > l.MaxWait {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > wait+time.Second
}
