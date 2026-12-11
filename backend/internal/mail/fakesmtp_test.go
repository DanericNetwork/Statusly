package mail

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// received is one mail the fake server took.
type received struct {
	from string
	to   []string
	data []byte
}

// fakeSMTP is just enough of an SMTP server to test against: EHLO,
// STARTTLS, AUTH PLAIN and LOGIN, MAIL, RCPT, DATA and QUIT.
type fakeSMTP struct {
	t        *testing.T
	ln       net.Listener
	port     int
	tls      *tls.Config
	implicit bool   // TLS from the first byte
	startTLS bool   // offer STARTTLS
	mechs    string // AUTH mechanisms to offer, such as "PLAIN LOGIN"
	user     string // when set, MAIL needs a successful AUTH first
	pass     string
	refuse   string // RCPT TO this address is refused
	got      chan received
	wg       *sync.WaitGroup
}

// testCert is a self-signed certificate for 127.0.0.1, and a pool that
// trusts it.
var testCert, testRoots = func() (tls.Certificate, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake smtp"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		DNSNames:              []string{"localhost"},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}()

// freePort returns a port nothing listens on, for a server that is down.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// start listens on port (0 picks one) and serves until the test ends.
func (f *fakeSMTP) start(t *testing.T, port int) *fakeSMTP {
	t.Helper()
	f.t = t
	f.tls = &tls.Config{Certificates: []tls.Certificate{testCert}, MinVersion: tls.VersionTLS12}
	f.got = make(chan received, 10)
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	if f.implicit {
		ln = tls.NewListener(ln, f.tls)
	}
	f.ln = ln
	f.port = ln.Addr().(*net.TCPAddr).Port
	f.wg = &sync.WaitGroup{}
	f.wg.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			f.wg.Go(func() { f.serve(conn) })
		}
	})
	t.Cleanup(f.stop)
	return f
}

func (f *fakeSMTP) stop() {
	_ = f.ln.Close()
	f.wg.Wait()
}

// next waits for the next mail.
func (f *fakeSMTP) next(timeout time.Duration) (received, bool) {
	select {
	case r := <-f.got:
		return r, true
	case <-time.After(timeout):
		return received{}, false
	}
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	tp := textproto.NewConn(conn)
	_, encrypted := conn.(*tls.Conn)
	authed := f.user == ""
	var from string
	var to []string
	reply := func(lines ...string) {
		for _, l := range lines {
			_ = tp.PrintfLine("%s", l)
		}
	}
	reply("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			lines := []string{"250-fake"}
			if f.startTLS && !encrypted {
				lines = append(lines, "250-STARTTLS")
			}
			if f.mechs != "" {
				lines = append(lines, "250-AUTH "+f.mechs)
			}
			reply(append(lines, "250 8BITMIME")...)
		case "STARTTLS":
			reply("220 go ahead")
			tc := tls.Server(conn, f.tls)
			if tc.Handshake() != nil {
				return
			}
			conn, tp, encrypted = tc, textproto.NewConn(tc), true
		case "AUTH":
			mech, initial, _ := strings.Cut(arg, " ")
			var user, pass string
			switch strings.ToUpper(mech) {
			case "PLAIN":
				b, _ := base64.StdEncoding.DecodeString(initial)
				parts := bytes.Split(b, []byte{0})
				if len(parts) == 3 {
					user, pass = string(parts[1]), string(parts[2])
				}
			case "LOGIN":
				read := func(prompt string) string {
					reply("334 " + base64.StdEncoding.EncodeToString([]byte(prompt)))
					l, _ := tp.ReadLine()
					b, _ := base64.StdEncoding.DecodeString(l)
					return string(b)
				}
				user, pass = read("Username:"), read("Password:")
			}
			if user == f.user && pass == f.pass {
				authed = true
				reply("235 2.7.0 Authentication successful")
			} else {
				reply("535 5.7.8 Authentication credentials invalid")
			}
		case "MAIL":
			if !authed {
				reply("530 5.7.0 Authentication required")
				continue
			}
			from, to = strings.Trim(strings.TrimPrefix(arg, "FROM:"), "<>"), nil
			if i := strings.IndexByte(from, '>'); i >= 0 {
				from = from[:i]
			}
			reply("250 OK")
		case "RCPT":
			addr := strings.Trim(strings.TrimPrefix(arg, "TO:"), "<>")
			if addr == f.refuse {
				reply("550 5.1.1 No such user")
				continue
			}
			to = append(to, addr)
			reply("250 OK")
		case "DATA":
			reply("354 go on")
			data, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			f.got <- received{from: from, to: to, data: data}
			reply("250 OK queued")
		case "RSET", "NOOP":
			reply("250 OK")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("502 not implemented")
		}
	}
}
