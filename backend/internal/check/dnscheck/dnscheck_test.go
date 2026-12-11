package dnscheck

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// DNS record types and response codes the stub server knows.
const (
	qtypeA     = 1
	qtypeNS    = 2
	qtypeCNAME = 5
	qtypeMX    = 15
	qtypeTXT   = 16
	qtypeAAAA  = 28
	qtypeSRV   = 33

	rcodeServFail = 2
	rcodeNXDomain = 3
)

type answer struct {
	qtype uint16
	rdata []byte
}

// zone is the stub server's data, keyed by rooted lower-case name. A name
// that isn't in it answers NXDOMAIN, one without records of the asked type
// answers with no records (NODATA).
type zone map[string][]answer

// testZone holds every record the tests look up.
var testZone = zone{
	"example.test.": {
		{qtypeA, addr("192.0.2.1")},
		{qtypeAAAA, addr("2001:db8::1")},
	},
	"two.test.": {
		{qtypeA, addr("192.0.2.1")},
		{qtypeA, addr("192.0.2.2")},
	},
	"v4only.test.": {
		{qtypeA, addr("192.0.2.3")},
	},
	"www.example.test.": {
		{qtypeCNAME, name("target.example.test.")},
	},
	"mail.test.": {
		{qtypeMX, mx(10, "mx1.example.test.")},
		{qtypeMX, mx(20, "mx2.example.test.")},
		{qtypeTXT, txt("v=spf1 -all")},
		{qtypeTXT, txt("hello ", "world")},
		{qtypeNS, name("ns1.example.test.")},
		{qtypeNS, name("ns2.example.test.")},
	},
	"_sip._tcp.example.test.": {
		{qtypeSRV, srv(10, 5, 5060, "sip.example.test.")},
	},
	// The stub answers SERVFAIL for this name.
	"broken.test.": nil,
}

func addr(s string) []byte { return netip.MustParseAddr(s).AsSlice() }

func name(n string) []byte {
	var b []byte
	for label := range strings.SplitSeq(strings.TrimSuffix(n, "."), ".") {
		b = append(b, byte(len(label)))
		b = append(b, label...)
	}
	return append(b, 0)
}

func mx(pref uint16, host string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, pref), name(host)...)
}

func txt(parts ...string) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, byte(len(p)))
		b = append(b, p...)
	}
	return b
}

func srv(priority, weight, port uint16, target string) []byte {
	b := binary.BigEndian.AppendUint16(nil, priority)
	b = binary.BigEndian.AppendUint16(b, weight)
	b = binary.BigEndian.AppendUint16(b, port)
	return append(b, name(target)...)
}

// stubServer answers DNS queries over UDP from z and returns its address.
// A name's CNAME records come with every answer about it, the way a
// recursive resolver puts them in front of the records it followed them to.
func stubServer(t *testing.T, z zone) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if resp := respond(z, buf[:n]); resp != nil {
				_, _ = conn.WriteTo(resp, from)
			}
		}
	}()
	return conn.LocalAddr().String()
}

// respond builds the answer to one query, or nil for a malformed one.
func respond(z zone, q []byte) []byte {
	if len(q) < 12 {
		return nil
	}
	// The question: labels up to the root, then type and class.
	end := 12
	var labels []string
	for end < len(q) && q[end] != 0 {
		l := int(q[end])
		if end+1+l > len(q) {
			return nil
		}
		labels = append(labels, strings.ToLower(string(q[end+1:end+1+l])))
		end += 1 + l
	}
	end += 5
	if end > len(q) {
		return nil
	}
	qname := strings.Join(labels, ".") + "."
	qtype := binary.BigEndian.Uint16(q[end-4:])

	var rcode uint16
	var answers []answer
	records, known := z[qname]
	switch {
	case !known:
		rcode = rcodeNXDomain
	case qname == "broken.test.":
		rcode = rcodeServFail
	}
	for _, a := range records {
		if a.qtype == qtype || a.qtype == qtypeCNAME {
			answers = append(answers, a)
		}
	}

	const qr, aa, ra = 1 << 15, 1 << 10, 1 << 7
	rd := binary.BigEndian.Uint16(q[2:]) & (1 << 8)
	resp := append([]byte{}, q[:2]...)
	resp = binary.BigEndian.AppendUint16(resp, qr|aa|rd|ra|rcode)
	resp = binary.BigEndian.AppendUint16(resp, 1)
	resp = binary.BigEndian.AppendUint16(resp, uint16(len(answers)))
	resp = binary.BigEndian.AppendUint16(resp, 0)
	resp = binary.BigEndian.AppendUint16(resp, 0)
	resp = append(resp, q[12:end]...)
	for _, a := range answers {
		resp = append(resp, 0xC0, 12) // the owner: a pointer to the question's name
		resp = binary.BigEndian.AppendUint16(resp, a.qtype)
		resp = binary.BigEndian.AppendUint16(resp, 1) // class IN
		resp = binary.BigEndian.AppendUint32(resp, 300)
		resp = binary.BigEndian.AppendUint16(resp, uint16(len(a.rdata)))
		resp = append(resp, a.rdata...)
	}
	return resp
}

// run validates cfg and checks it the way the check engine does.
func run(t *testing.T, cfg map[string]any, timeout time.Duration) check.Result {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := New()
	if err := c.Validate(raw); err != nil {
		t.Fatalf("Validate(%s): %v", raw, err)
	}
	return check.Run(t.Context(), c, raw, timeout, discard)
}

func TestCheck(t *testing.T) {
	server := stubServer(t, testZone)
	tests := []struct {
		name     string
		host     string
		typ      string
		expected string
		status   check.Status
		message  string
	}{
		{"a resolves", "example.test", "A", "", check.Up, "resolves to 192.0.2.1"},
		{"a match", "example.test", "A", "192.0.2.1", check.Up, "resolves to 192.0.2.1"},
		{"a mismatch", "example.test", "A", "192.0.2.9", check.Down, "expected 192.0.2.9, got 192.0.2.1"},
		{"a nxdomain", "missing.test", "A", "", check.Down, "no A record found for missing.test"},
		{"a nxdomain with expected", "missing.test.", "", "192.0.2.1", check.Down, "no A record found for missing.test"},
		{"aaaa match in another form", "example.test", "AAAA", "2001:DB8:0:0::1", check.Up, "resolves to 2001:db8::1"},
		{"aaaa nodata", "v4only.test", "AAAA", "", check.Down, "no AAAA record found for v4only.test"},
		{"cname match", "www.example.test", "CNAME", "Target.Example.Test.", check.Up, "resolves to target.example.test"},
		{"cname mismatch", "www.example.test", "CNAME", "other.example.test", check.Down, "expected other.example.test, got target.example.test"},
		{"no cname", "example.test", "CNAME", "", check.Down, "no CNAME record found for example.test"},
		{"mx match", "mail.test", "MX", "mx2.example.test", check.Up, "resolves to 10 mx1.example.test, 20 mx2.example.test"},
		{"mx mismatch", "mail.test", "MX", "mx3.example.test", check.Down, "expected mx3.example.test, got 10 mx1.example.test, 20 mx2.example.test"},
		{"txt match", "mail.test", "TXT", "hello world", check.Up, `resolves to "v=spf1 -all", "hello world"`},
		{"txt mismatch", "mail.test", "TXT", "v=spf1 +all", check.Down, `expected v=spf1 +all, got "v=spf1 -all", "hello world"`},
		{"txt nxdomain", "missing.test", "TXT", "", check.Down, "no TXT record found for missing.test"},
		{"ns match", "mail.test", "NS", "NS2.example.test", check.Up, "resolves to ns1.example.test, ns2.example.test"},
		{"ns mismatch", "mail.test", "NS", "ns3.example.test", check.Down, "expected ns3.example.test, got ns1.example.test, ns2.example.test"},
		{"srv match", "_sip._tcp.example.test", "SRV", "sip.example.test", check.Up, "resolves to 10 5 5060 sip.example.test"},
		{"srv mismatch", "_sip._tcp.example.test", "SRV", "pbx.example.test", check.Down, "expected pbx.example.test, got 10 5 5060 sip.example.test"},
		{"servfail", "broken.test", "A", "", check.Down, "DNS: server misbehaving"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := map[string]any{"hostname": tt.host, "resolver": server}
			if tt.typ != "" {
				cfg["record_type"] = tt.typ
			}
			if tt.expected != "" {
				cfg["expected"] = tt.expected
			}
			res := run(t, cfg, 5*time.Second)
			if res.Status != tt.status || res.Message != tt.message {
				t.Errorf("got %s %q, want %s %q", res.Status, res.Message, tt.status, tt.message)
			}
			if res.Latency <= 0 {
				t.Errorf("latency %v, want > 0", res.Latency)
			}
		})
	}
}

// An expected value matches any of the records, whatever their order.
func TestCheckMatchesAnyRecord(t *testing.T) {
	server := stubServer(t, testZone)
	for _, want := range []string{"192.0.2.1", "192.0.2.2"} {
		res := run(t, map[string]any{"hostname": "two.test", "resolver": server, "expected": want}, 5*time.Second)
		if res.Status != check.Up || !strings.Contains(res.Message, "192.0.2.1") || !strings.Contains(res.Message, "192.0.2.2") {
			t.Errorf("expected %s: got %s %q, want up with both addresses", want, res.Status, res.Message)
		}
	}
}

func TestCheckTimeout(t *testing.T) {
	// A server that never answers.
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// A whole second, so the message's rounding hides the time a busy
	// machine takes to start the check.
	start := time.Now()
	res := run(t, map[string]any{"hostname": "example.test", "resolver": conn.LocalAddr().String()}, time.Second)
	if res.Status != check.Down || res.Message != "timed out after 1s" {
		t.Errorf("got %s %q, want down %q", res.Status, res.Message, "timed out after 1s")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the check took %v, past its timeout", took)
	}
}

func TestCheckNoServer(t *testing.T) {
	// A port nothing listens on any more.
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := conn.LocalAddr().String()
	_ = conn.Close()

	res := run(t, map[string]any{"hostname": "example.test", "resolver": server}, 5*time.Second)
	if want := "no DNS server answers at " + server; res.Status != check.Down || res.Message != want {
		t.Errorf("got %s %q, want down %q", res.Status, res.Message, want)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		config string
		field  string // "" means valid
		whole  string // an error about the config as a whole
	}{
		{"minimal", `{"hostname": "example.com"}`, "", ""},
		{"rooted name", `{"hostname": "example.com."}`, "", ""},
		{"underscores", `{"hostname": "_sip._tcp.example.com", "record_type": "SRV"}`, "", ""},
		{"lower-case type", `{"hostname": "example.com", "record_type": "mx"}`, "", ""},
		{"resolver ip", `{"hostname": "example.com", "resolver": "1.1.1.1"}`, "", ""},
		{"resolver ip port", `{"hostname": "example.com", "resolver": "1.1.1.1:5353"}`, "", ""},
		{"resolver ipv6", `{"hostname": "example.com", "resolver": "2606:4700:4700::1111"}`, "", ""},
		{"resolver ipv6 port", `{"hostname": "example.com", "resolver": "[2606:4700:4700::1111]:53"}`, "", ""},
		{"txt expected any text", `{"hostname": "example.com", "record_type": "TXT", "expected": "v=spf1 include:_spf.example.com ~all"}`, "", ""},
		{"no hostname", `{}`, "hostname", ""},
		{"ip as hostname", `{"hostname": "192.0.2.1"}`, "hostname", ""},
		{"bad hostname", `{"hostname": "exa mple.com"}`, "hostname", ""},
		{"empty label", `{"hostname": "example..com"}`, "hostname", ""},
		{"hyphen at label end", `{"hostname": "example-.com"}`, "hostname", ""},
		{"long label", `{"hostname": "` + strings.Repeat("a", 64) + `.com"}`, "hostname", ""},
		{"long name", `{"hostname": "` + strings.Repeat("a.", 127) + `com"}`, "hostname", ""},
		{"unknown type", `{"hostname": "example.com", "record_type": "PTR"}`, "record_type", ""},
		{"resolver name", `{"hostname": "example.com", "resolver": "dns.google"}`, "resolver", ""},
		{"resolver port 0", `{"hostname": "example.com", "resolver": "1.1.1.1:0"}`, "resolver", ""},
		{"a expects ipv6", `{"hostname": "example.com", "expected": "2001:db8::1"}`, "expected", ""},
		{"a expects text", `{"hostname": "example.com", "expected": "up"}`, "expected", ""},
		{"aaaa expects ipv4", `{"hostname": "example.com", "record_type": "AAAA", "expected": "192.0.2.1"}`, "expected", ""},
		{"mx expects ip", `{"hostname": "example.com", "record_type": "MX", "expected": "192.0.2.1"}`, "expected", ""},
		{"long txt", `{"hostname": "example.com", "record_type": "TXT", "expected": "` + strings.Repeat("a", 1001) + `"}`, "expected", ""},
		{"wrong kind", `{"hostname": 1}`, "hostname", ""},
		{"unknown setting", `{"hostname": "example.com", "port": 53}`, "", `unknown setting "port"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := New().Validate(json.RawMessage(tt.config))
			var fields check.FieldErrors
			isFields := errors.As(err, &fields)
			switch {
			case tt.field == "" && tt.whole == "":
				if err != nil {
					t.Errorf("got %v, want valid", err)
				}
			case tt.field != "":
				if !isFields || fields[tt.field] == "" || len(fields) != 1 {
					t.Errorf("got %v, want an error on %s only", err, tt.field)
				}
			default:
				if err == nil || isFields || err.Error() != tt.whole {
					t.Errorf("got %v, want %q", err, tt.whole)
				}
			}
		})
	}
}
