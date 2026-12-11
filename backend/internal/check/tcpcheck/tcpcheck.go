// Package tcpcheck is the "tcp" monitor type: does a host accept
// connections on a port. It suits anything that speaks TCP but not HTTP,
// such as a database, SSH, a mail server or a game server. A check opens a
// connection and closes it at once, without sending anything.
package tcpcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the monitor type name the checker is registered under.
const Type = "tcp"

// Checker checks TCP ports. It is safe for concurrent use.
type Checker struct{}

// New returns the checker.
func New() *Checker { return &Checker{} }

// Validate checks a config; see Config for the settings.
func (*Checker) Validate(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// Check connects to the port once. ctx's deadline is the monitor's timeout
// and bounds the DNS lookup and the connect together.
func (*Checker) Check(ctx context.Context, raw json.RawMessage) check.Result {
	cfg, err := parse(raw)
	if err != nil {
		return down(err.Error())
	}
	start := time.Now()
	var limit time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		limit = deadline.Sub(start)
	}

	// The latency is the connect alone, without the DNS lookup. Control
	// runs right before each connect attempt, so the attempt that worked
	// says when its connect started. With IPv4 and IPv6 addresses the
	// dialer may try two at once, hence the lock.
	var mu sync.Mutex
	started := map[string]time.Time{}
	dialer := &net.Dialer{
		ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
			mu.Lock()
			started[address] = time.Now()
			mu.Unlock()
			return nil
		},
	}
	conn, err := dialer.DialContext(ctx, "tcp", cfg.address())
	connected := time.Now()
	if err != nil {
		return down(describe(ctx, err, limit))
	}
	remote := conn.RemoteAddr().String()
	_ = conn.Close()

	mu.Lock()
	from, ok := started[remote]
	mu.Unlock()
	if !ok {
		from = start
	}
	return check.Result{Status: check.Up, Latency: connected.Sub(from), Message: "connected to " + remote}
}

func down(msg string) check.Result { return check.Result{Status: check.Down, Message: msg} }

// describe turns a dial error into one short line.
func describe(ctx context.Context, err error, limit time.Duration) string {
	if reason := check.TimeoutReason(ctx, err, limit); reason != "" {
		return reason
	}
	if reason := check.NetReason(err); reason != "" {
		return reason
	}
	// A *net.OpError repeats "dial tcp" and the address; the reason is enough.
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Err != nil {
		return opErr.Err.Error()
	}
	return err.Error()
}
