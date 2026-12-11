// Package smtptest is a fake SMTP server for tests, and a parser for the
// mail it receives.
package smtptest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Received is one mail the fake server took.
type Received struct {
	From string
	To   []string
	Data []byte
}

// Server is just enough of an SMTP server to test against: EHLO,
// STARTTLS, AUTH PLAIN and LOGIN, MAIL, RCPT, DATA and QUIT.
type Server struct {
	Implicit bool   // TLS from the first byte
	StartTLS bool   // offer STARTTLS
	Mechs    string // AUTH mechanisms to offer, such as "PLAIN LOGIN"
	User     string // when set, MAIL needs a successful AUTH first
	Pass     string
	Refuse   string // RCPT TO this address is refused
	// Port is where the server listens, once started.
	Port int

	ln  net.Listener
	tls *tls.Config
	got chan Received
	wg  *sync.WaitGroup
}

// testCert is a self-signed certificate for 127.0.0.1.
var testCert = func() tls.Certificate {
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
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}()

// Roots is a pool that trusts the fake server's certificate.
var Roots = func() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(testCert.Leaf)
	return pool
}()

// FreePort returns a port nothing listens on, for a server that is down.
func FreePort(t testing.TB) int {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// Start listens on port (0 picks one) and serves until the test ends.
func (f *Server) Start(t testing.TB, port int) *Server {
	t.Helper()
	f.tls = &tls.Config{Certificates: []tls.Certificate{testCert}, MinVersion: tls.VersionTLS12}
	f.got = make(chan Received, 10)
	ln, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	if f.Implicit {
		ln = tls.NewListener(ln, f.tls)
	}
	f.ln = ln
	f.Port = ln.Addr().(*net.TCPAddr).Port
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

func (f *Server) stop() {
	_ = f.ln.Close()
	f.wg.Wait()
}

// Next waits for the next mail.
func (f *Server) Next(timeout time.Duration) (Received, bool) {
	select {
	case r := <-f.got:
		return r, true
	case <-time.After(timeout):
		return Received{}, false
	}
}

func (f *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	tp := textproto.NewConn(conn)
	_, encrypted := conn.(*tls.Conn)
	authed := f.User == ""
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
			if f.StartTLS && !encrypted {
				lines = append(lines, "250-STARTTLS")
			}
			if f.Mechs != "" {
				lines = append(lines, "250-AUTH "+f.Mechs)
			}
			reply(append(lines, "250 8BITMIME")...)
		case "STARTTLS":
			reply("220 go ahead")
			tc := tls.Server(conn, f.tls)
			if tc.HandshakeContext(context.Background()) != nil {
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
			if user == f.User && pass == f.Pass {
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
			if addr == f.Refuse {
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
			f.got <- Received{From: from, To: to, Data: data}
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

// Message is a received mail taken apart.
type Message struct {
	Header      mail.Header
	Subject     string
	Text, HTML  string
	ContentType string
}

// Parse takes a received mail apart, decoding the subject and both parts.
func Parse(t testing.TB, data []byte) Message {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("read message: %v\n%s", err, data)
	}
	p := Message{Header: msg.Header}
	if p.Subject, err = new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	p.ContentType = mt
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		part, err := mr.NextPart() // decodes quoted-printable
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(part)
		switch ct, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type")); ct {
		case "text/plain":
			p.Text = string(b)
		case "text/html":
			p.HTML = string(b)
		}
	}
	return p
}
