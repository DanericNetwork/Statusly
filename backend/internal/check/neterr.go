package check

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

// TimeoutReason says why a check stopped early: "timed out after 10s" when
// its time ran out, "canceled" when it was canceled, or "" for any other
// error. limit is the time the check had when it started, 0 when unknown.
func TimeoutReason(ctx context.Context, err error, limit time.Duration) string {
	var netErr net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		if limit <= 0 {
			return "timed out"
		}
		return "timed out after " + roundLimit(limit).String()
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return ""
}

// roundLimit rounds a timeout measured at the start of a check back to
// the configured value: whole seconds, or milliseconds below a second.
func roundLimit(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(time.Second)
	}
	return d.Round(time.Millisecond)
}

// NetReason names a network failure in a few words, such as "connection
// refused" or "DNS: no such host example.invalid", or returns "" for any
// other error.
func NetReason(err error) string {
	var dnsErr *net.DNSError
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
	}
	return ""
}
