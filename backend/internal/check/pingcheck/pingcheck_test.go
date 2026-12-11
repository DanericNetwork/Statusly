package pingcheck

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		config string
		field  string // the one field with an error, or ""
		whole  string // part of an error about the whole config, or ""
	}{
		{"name", `{"host": "router.example.com"}`, "", ""},
		{"name with a trailing dot", `{"host": "example.com."}`, "", ""},
		{"IPv4", `{"host": "192.0.2.1", "count": 1}`, "", ""},
		{"IPv6", `{"host": "2001:db8::1", "count": 5}`, "", ""},
		{"IPv6 with a zone", `{"host": "fe80::1%eth0"}`, "", ""},
		{"spaces around", `{"host": " 192.0.2.1 "}`, "", ""},
		{"no host", `{}`, "host", ""},
		{"blank host", `{"host": "  "}`, "host", ""},
		{"URL", `{"host": "https://example.com"}`, "host", ""},
		{"port", `{"host": "example.com:80"}`, "host", ""},
		{"path", `{"host": "example.com/health"}`, "host", ""},
		{"space inside", `{"host": "exa mple.com"}`, "host", ""},
		{"empty label", `{"host": "a..b"}`, "host", ""},
		{"label starts with a hyphen", `{"host": "-a.example.com"}`, "host", ""},
		{"label too long", `{"host": "` + strings.Repeat("a", 64) + `.com"}`, "host", ""},
		{"name too long", `{"host": "` + strings.Repeat("a.", 127) + `com"}`, "host", ""},
		{"zero packets", `{"host": "192.0.2.1", "count": 0}`, "count", ""},
		{"too many packets", `{"host": "192.0.2.1", "count": 6}`, "count", ""},
		{"count not a whole number", `{"host": "192.0.2.1", "count": 2.5}`, "count", ""},
		{"count as text", `{"host": "192.0.2.1", "count": "3"}`, "count", ""},
		{"host not text", `{"host": 5}`, "host", ""},
		{"unknown setting", `{"host": "192.0.2.1", "timeout": 5}`, "", `unknown setting "timeout"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := New().Validate(json.RawMessage(tt.config))
			fe, isFields := errors.AsType[check.FieldErrors](err)
			switch {
			case tt.field == "" && tt.whole == "":
				if err != nil {
					t.Errorf("Validate: %v", err)
				}
			case tt.whole != "":
				if err == nil || isFields || !strings.Contains(err.Error(), tt.whole) {
					t.Errorf("Validate = %v, want an error about %q", err, tt.whole)
				}
			default:
				if _, ok := fe[tt.field]; !ok || len(fe) != 1 {
					t.Errorf("Validate = %v, want only %s", err, tt.field)
				}
			}
		})
	}
}

// skipWithoutICMP skips a test on a machine where this process may not open
// an unprivileged ICMP socket, such as Linux with the default
// net.ipv4.ping_group_range.
func skipWithoutICMP(t *testing.T) {
	t.Helper()
	conn, err := icmp.ListenPacket("udp4", "127.0.0.1")
	if err != nil {
		t.Skipf("no unprivileged ICMP sockets here: %v", err)
	}
	_ = conn.Close()
}

func TestCheckLoopback(t *testing.T) {
	skipWithoutICMP(t)
	res := check.Run(t.Context(), New(), json.RawMessage(`{"host": "127.0.0.1", "count": 2}`), 2*time.Second, nil)
	if res.Status != check.Up || res.Message != "0% packet loss (2/2 replies)" {
		t.Fatalf("Check = %+v, want up with 0%% packet loss (2/2 replies)", res)
	}
	// Two packets 200 ms apart; the latency is the round trip, not that.
	if res.Latency <= 0 || res.Latency >= Interval {
		t.Errorf("latency = %v, want the average round trip", res.Latency)
	}
}

func TestCheckUnreachable(t *testing.T) {
	skipWithoutICMP(t)
	// TEST-NET-1 (RFC 5737) is never routed, so nothing answers.
	timeout := 700 * time.Millisecond
	start := time.Now()
	res := check.Run(t.Context(), New(), json.RawMessage(`{"host": "192.0.2.1"}`), timeout, nil)
	took := time.Since(start)
	if res.Status != check.Down || !strings.HasPrefix(res.Message, "100% packet loss (0/3 replies)") {
		t.Fatalf("Check = %+v, want down with 100%% packet loss (0/3 replies)", res)
	}
	if took > timeout+200*time.Millisecond {
		t.Errorf("took %v, want at most the timeout of %v", took, timeout)
	}
}

func TestCheckDNS(t *testing.T) {
	res := check.Run(t.Context(), New(), json.RawMessage(`{"host": "statusly.invalid"}`), 5*time.Second, nil)
	if res.Status != check.Down || !strings.HasPrefix(res.Message, "DNS: ") {
		t.Fatalf("Check = %+v, want down with a DNS message", res)
	}
}

// fakeConn answers echo requests the way answer says, without a network.
type fakeConn struct {
	// answer returns the replies to request seq, each sent after delay.
	answer   func(seq int, echo *icmp.Echo) []reply
	writeErr error
	replies  chan []byte

	mu       sync.Mutex
	deadline time.Time
	changed  chan struct{} // wakes a waiting ReadFrom on a new deadline
}

type reply struct {
	echo  icmp.Echo
	delay time.Duration
}

func newFakeConn(answer func(seq int, echo *icmp.Echo) []reply) *fakeConn {
	return &fakeConn{answer: answer, replies: make(chan []byte, 32), changed: make(chan struct{}, 1)}
}

func (c *fakeConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	m, err := icmp.ParseMessage(1, b)
	if err != nil {
		return 0, err
	}
	echo := m.Body.(*icmp.Echo)
	for _, r := range c.answer(echo.Seq, echo) {
		msg, err := (&icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &r.echo}).Marshal(nil)
		if err != nil {
			return 0, err
		}
		time.AfterFunc(r.delay, func() { c.replies <- msg })
	}
	return len(b), nil
}

// SetReadDeadline replaces the deadline a waiting ReadFrom uses.
func (c *fakeConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	select {
	case c.changed <- struct{}{}:
	default:
	}
	return nil
}

func (c *fakeConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		c.mu.Lock()
		d := c.deadline
		c.mu.Unlock()
		timer := time.NewTimer(time.Until(d))
		select {
		case msg := <-c.replies:
			timer.Stop()
			return copy(b, msg), &net.UDPAddr{}, nil
		case <-timer.C:
			return 0, nil, os.ErrDeadlineExceeded
		case <-c.changed:
			timer.Stop()
		}
	}
}

func echoBack(echo *icmp.Echo, delay time.Duration) reply {
	return reply{echo: icmp.Echo{ID: echo.ID, Seq: echo.Seq, Data: echo.Data}, delay: delay}
}

func TestPing(t *testing.T) {
	tests := []struct {
		name    string
		count   int
		answer  func(seq int, echo *icmp.Echo) []reply
		status  check.Status
		message string
	}{
		{
			name:    "all replies",
			count:   3,
			answer:  func(_ int, e *icmp.Echo) []reply { return []reply{echoBack(e, 10*time.Millisecond)} },
			status:  check.Up,
			message: "0% packet loss (3/3 replies)",
		},
		{
			name:  "one lost",
			count: 3,
			answer: func(seq int, e *icmp.Echo) []reply {
				if seq == 1 {
					return nil
				}
				return []reply{echoBack(e, 0)}
			},
			status:  check.Up,
			message: "33% packet loss (2/3 replies)",
		},
		{
			name:  "one reply of five",
			count: 5,
			answer: func(seq int, e *icmp.Echo) []reply {
				if seq != 4 {
					return nil
				}
				return []reply{echoBack(e, 0)}
			},
			status:  check.Up,
			message: "80% packet loss (1/5 replies)",
		},
		{
			name:  "duplicates count once",
			count: 2,
			answer: func(seq int, e *icmp.Echo) []reply {
				if seq == 1 {
					return nil
				}
				return []reply{echoBack(e, 0), echoBack(e, 0), echoBack(e, 0)}
			},
			status:  check.Up,
			message: "50% packet loss (1/2 replies)",
		},
		{
			name:  "replies to other checks don't count",
			count: 2,
			answer: func(_ int, e *icmp.Echo) []reply {
				return []reply{{echo: icmp.Echo{ID: e.ID, Seq: e.Seq, Data: []byte("someone else")}}}
			},
			status:  check.Down,
			message: "100% packet loss (0/2 replies)",
		},
		{
			name:  "sequence numbers out of range don't count",
			count: 1,
			answer: func(_ int, e *icmp.Echo) []reply {
				return []reply{{echo: icmp.Echo{ID: e.ID, Seq: 7, Data: e.Data}}}
			},
			status:  check.Down,
			message: "100% packet loss (0/1 replies)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// A lost packet is waited for until the timeout.
			ctx, cancel := context.WithTimeout(t.Context(), 1200*time.Millisecond)
			defer cancel()
			deadline, _ := ctx.Deadline()
			res := ping(ctx, newFakeConn(tt.answer), &net.UDPAddr{}, v4, tt.count, deadline)
			if res.Status != tt.status || res.Message != tt.message {
				t.Fatalf("ping = %+v, want %s with %q", res, tt.status, tt.message)
			}
			if res.Status == check.Up && (res.Latency <= 0 || res.Latency > 100*time.Millisecond) {
				t.Errorf("latency = %v, want the average round trip", res.Latency)
			}
		})
	}
}

func TestPingWaitsForLateReplies(t *testing.T) {
	answer := func(_ int, e *icmp.Echo) []reply { return []reply{echoBack(e, 300*time.Millisecond)} }
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	res := ping(ctx, newFakeConn(answer), &net.UDPAddr{}, v4, 2, deadline)
	if res.Status != check.Up || res.Message != "0% packet loss (2/2 replies)" {
		t.Fatalf("ping = %+v, want up with 0%% packet loss (2/2 replies)", res)
	}
	if res.Latency < 300*time.Millisecond {
		t.Errorf("latency = %v, want at least the 300ms round trip", res.Latency)
	}
}

func TestPingSendErrorEndsEarly(t *testing.T) {
	conn := newFakeConn(nil)
	conn.writeErr = &net.OpError{Op: "write", Err: os.NewSyscallError("sendto", syscall.ENETUNREACH)}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	start := time.Now()
	res := ping(ctx, conn, &net.UDPAddr{}, v4, 2, deadline)
	if res.Status != check.Down || res.Message != "100% packet loss (0/2 replies): network unreachable" {
		t.Fatalf("ping = %+v, want down with the loss and the reason", res)
	}
	// Nothing is in flight once every send failed, so it stops after the
	// last attempt instead of waiting for the timeout.
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v, want it to stop after the last send", took)
	}
}

func TestPingCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	deadline, _ := ctx.Deadline()
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	res := ping(ctx, newFakeConn(func(int, *icmp.Echo) []reply { return nil }), &net.UDPAddr{}, v4, 1, deadline)
	if res.Status != check.Down || res.Message != "canceled" {
		t.Fatalf("ping = %+v, want down with canceled", res)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v, want it to stop when canceled", took)
	}
}
