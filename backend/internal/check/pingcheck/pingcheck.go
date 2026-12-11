// Package pingcheck is the "ping" monitor type: does a host answer ICMP
// echo. It suits routers, servers and devices without an HTTP service. A
// check sends a few echo requests and is up when at least one reply comes
// back; its message gives the packet loss, such as "0% packet loss (3/3
// replies)".
//
// It uses unprivileged ICMP sockets ("udp4" and "udp6" in
// golang.org/x/net/icmp), so the backend needs neither root nor
// CAP_NET_RAW. On Linux the process's group must be in the
// net.ipv4.ping_group_range sysctl, which the compose files set.
package pingcheck

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the monitor type name the checker is registered under.
const Type = "ping"

const (
	// DefaultCount is how many echo requests a check sends by default.
	DefaultCount = 3
	// MaxCount is the most echo requests one check sends.
	MaxCount = 5
	// Interval is the time between two echo requests: the shortest that
	// ping(8) allows a user without privileges.
	Interval = 200 * time.Millisecond

	maxHost = 253
	// noDeadline bounds a check whose context has no deadline. The check
	// engine always sets one: the monitor's timeout.
	noDeadline = 10 * time.Second
)

// Config is a ping monitor's config. Only host is required.
type Config struct {
	// Host is a host name or an IPv4 or IPv6 address.
	Host string `json:"host"`
	// Count is how many echo requests a check sends, 1 to MaxCount.
	// Missing means DefaultCount.
	Count *int `json:"count"`
}

// parse decodes and checks a config and fills in the defaults. A problem
// with one setting is a check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	c.Host = strings.TrimSpace(c.Host)
	if msg := checkHost(c.Host); msg != "" {
		fields["host"] = msg
	}
	if c.Count == nil {
		n := DefaultCount
		c.Count = &n
	}
	if *c.Count < 1 || *c.Count > MaxCount {
		fields["count"] = fmt.Sprintf("Send 1 to %d packets.", MaxCount)
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}

// checkHost says what is wrong with a host, or "". The messages match the
// tcp type's.
func checkHost(host string) string {
	switch {
	case host == "":
		return "Enter a host name or IP address."
	case strings.Contains(host, "/"):
		return "Enter only the host, without http:// or a path."
	case len(host) > maxHost:
		return fmt.Sprintf("Use at most %d characters.", maxHost)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	if _, port, err := net.SplitHostPort(host); err == nil && port != "" {
		return "Enter only the host, without a port."
	}
	if !validName(host) {
		return "Enter a host name, such as router.example.com, or an IP address."
	}
	return ""
}

// validName reports whether s is a DNS name: dot-separated labels of 1 to
// 63 letters, digits, hyphens and underscores, none starting or ending with
// a hyphen. A trailing dot is allowed.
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

// Checker pings hosts. It is safe for concurrent use: every check opens its
// own socket.
type Checker struct{}

// New returns the checker.
func New() *Checker { return &Checker{} }

// Validate checks a config; see Config for the settings.
func (*Checker) Validate(raw json.RawMessage) error {
	_, err := parse(raw)
	return err
}

// family is what differs between ICMP for IPv4 and for IPv6.
type family struct {
	network, listen string
	proto           int
	request, reply  icmp.Type
}

var (
	v4 = family{network: "udp4", listen: "0.0.0.0", proto: 1, request: ipv4.ICMPTypeEcho, reply: ipv4.ICMPTypeEchoReply}
	v6 = family{network: "udp6", listen: "::", proto: 58, request: ipv6.ICMPTypeEchoRequest, reply: ipv6.ICMPTypeEchoReply}
)

// Check resolves the host, sends Count echo requests Interval apart and
// waits for the replies until all are in or ctx's deadline, the monitor's
// timeout, passes.
func (*Checker) Check(ctx context.Context, raw json.RawMessage) check.Result {
	cfg, err := parse(raw)
	if err != nil {
		return down(err.Error())
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(noDeadline)
	}
	addr, err := resolve(ctx, cfg.Host)
	if err != nil {
		return down(err.Error())
	}
	f := v4
	if addr.Is6() {
		f = v6
	}
	conn, err := icmp.ListenPacket(f.network, f.listen)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
			return down("this process may not ping: add its group to net.ipv4.ping_group_range")
		}
		return down("can't open an ICMP socket: " + describe(err))
	}
	defer conn.Close()
	return ping(ctx, conn, &net.UDPAddr{IP: addr.AsSlice(), Zone: addr.Zone()}, f, *cfg.Count, deadline)
}

func down(msg string) check.Result { return check.Result{Status: check.Down, Message: msg} }

// resolve turns host into the address to ping: an IP address as it is, a
// name as its first address from DNS.
func resolve(ctx context.Context, host string) (netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap(), nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	switch {
	case err != nil:
		if reason := check.NetReason(err); reason != "" {
			return netip.Addr{}, errors.New(reason)
		}
		return netip.Addr{}, fmt.Errorf("DNS: %w", err)
	case len(addrs) == 0:
		return netip.Addr{}, errors.New("DNS: no address for " + host)
	}
	return addrs[0].Unmap(), nil
}

// packetConn is the part of *icmp.PacketConn a ping uses.
type packetConn interface {
	ReadFrom(b []byte) (int, net.Addr, error)
	WriteTo(b []byte, dst net.Addr) (int, error)
	SetReadDeadline(t time.Time) error
}

// ping sends count echo requests to dst and counts the replies until all
// are in or deadline passes.
//
// Replies are matched on a random payload, not on the echo ID: on Linux
// the kernel replaces the ID with the socket's port, and elsewhere an ICMP
// socket may see the replies meant for other sockets.
func ping(ctx context.Context, conn packetConn, dst net.Addr, f family, count int, deadline time.Time) check.Result {
	token := make([]byte, 16)
	_, _ = rand.Read(token)
	id := int(token[0])<<8 | int(token[1])

	// A canceled check (the engine shutting down) stops reading at once.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	defer stop()

	sentAt := make([]time.Time, count)
	replied := make([]bool, count)
	attempts, sent, received := 0, 0, 0
	var total time.Duration
	var fault error // the first error sending or reading
	buf := make([]byte, 1500)
	next := time.Now()
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if attempts < count && !time.Now().Before(next) {
			seq := attempts
			attempts++
			next = next.Add(Interval)
			msg := icmp.Message{Type: f.request, Body: &icmp.Echo{ID: id, Seq: seq, Data: token}}
			b, err := msg.Marshal(nil)
			if err == nil {
				sentAt[seq] = time.Now()
				_, err = conn.WriteTo(b, dst)
			}
			if err != nil {
				fault = firstErr(fault, err)
				continue
			}
			sent++
			continue
		}
		if attempts == count && received == sent {
			break
		}

		until := deadline
		if attempts < count && next.Before(until) {
			until = next
		}
		_ = conn.SetReadDeadline(until)
		// After setting the deadline, so a cancel that came in between
		// isn't overwritten and lost.
		if ctx.Err() != nil {
			break
		}
		n, _, err := conn.ReadFrom(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil {
			fault = firstErr(fault, err)
			break
		}
		if seq, ok := match(buf[:n], f, token, count); ok && !replied[seq] {
			replied[seq] = true
			received++
			total += time.Since(sentAt[seq])
		}
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		return down("canceled")
	}
	lost := count - received
	msg := fmt.Sprintf("%d%% packet loss (%d/%d replies)", (lost*100+count/2)/count, received, count)
	if received == 0 {
		if fault != nil {
			msg += ": " + describe(fault)
		}
		return down(msg)
	}
	return check.Result{Status: check.Up, Latency: total / time.Duration(received), Message: msg}
}

func firstErr(first, err error) error {
	if first != nil {
		return first
	}
	return err
}

// match returns the sequence number of an echo reply to one of this
// check's requests.
func match(b []byte, f family, token []byte, count int) (int, bool) {
	m, err := icmp.ParseMessage(f.proto, b)
	if err != nil || m.Type != f.reply {
		return 0, false
	}
	echo, ok := m.Body.(*icmp.Echo)
	if !ok || !bytes.Equal(echo.Data, token) || echo.Seq < 0 || echo.Seq >= count {
		return 0, false
	}
	return echo.Seq, true
}

// describe turns a socket error into a few words.
func describe(err error) string {
	if reason := check.NetReason(err); reason != "" {
		return reason
	}
	// A *net.OpError repeats the addresses; the reason is enough.
	if sysErr, ok := errors.AsType[*os.SyscallError](err); ok {
		return sysErr.Err.Error()
	}
	return err.Error()
}
