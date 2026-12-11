package smtpmail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

const (
	// dialTimeout bounds connecting, sendTimeout the whole conversation, so
	// a server that hangs can't hold a worker or a test button for long.
	dialTimeout = 10 * time.Second
	sendTimeout = 30 * time.Second
)

// The smtp_tls options besides none, which sends everything in the clear.
const (
	securityStartTLS = "starttls"
	securityTLS      = "tls"
)

// server is the SMTP settings for one send.
type server struct {
	host     string
	port     int
	username string
	password string
	from     string
	security string
	// helo is the name this side gives in EHLO: the public URL's host.
	helo  string
	roots *x509.CertPool
}

// send delivers msg to every address in to, in one transaction: a refused
// address fails it before anything is sent. Every error says which step
// failed, with the server's own answer, so the admin can act on it.
func (s server) send(ctx context.Context, from string, to []string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	tlsConfig := &tls.Config{ServerName: s.host, RootCAs: s.roots, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: dialTimeout}
	var conn net.Conn
	var err error
	if s.security == securityTLS {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()
	// net/smtp has no contexts: a deadline bounds every read and write, and
	// a canceled context ends them at once.
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return fmt.Errorf("greeting from %s: %w", addr, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello(s.helo); err != nil {
		return fmt.Errorf("EHLO: %w", err)
	}
	if s.security == securityStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the server doesn't offer STARTTLS: choose tls or none, or another port")
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if s.username != "" {
		if err := c.Auth(s.auth(c)); err != nil {
			return fmt.Errorf("sign in as %s: %w", s.username, err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM %s: %w", from, err)
	}
	for _, addr := range to {
		if err := c.Rcpt(addr); err != nil {
			return fmt.Errorf("RCPT TO %s: %w", addr, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("send the message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("send the message: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("QUIT: %w", err)
	}
	return nil
}

// auth picks PLAIN, or LOGIN when the server offers only that (as some
// hosted mail services do).
func (s server) auth(c *smtp.Client) smtp.Auth {
	if _, mechs := c.Extension("AUTH"); !hasWord(mechs, "PLAIN") && hasWord(mechs, "LOGIN") {
		return &loginAuth{username: s.username, password: s.password, host: s.host}
	}
	return smtp.PlainAuth("", s.username, s.password, s.host)
}

func hasWord(list, word string) bool {
	for _, w := range strings.Fields(list) {
		if strings.EqualFold(w, word) {
			return true
		}
	}
	return false
}

// loginAuth is the LOGIN mechanism. Like smtp.PlainAuth it only sends the
// password over TLS or to localhost.
type loginAuth struct {
	username, password, host string
}

func (a *loginAuth) Start(srv *smtp.ServerInfo) (string, []byte, error) {
	if !srv.TLS && !isLocalhost(srv.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	if srv.Name != a.host {
		return "", nil, errors.New("wrong host name")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSuffix(string(fromServer), ":")) {
	case "username":
		return []byte(a.username), nil
	case "password":
		return []byte(a.password), nil
	}
	return nil, fmt.Errorf("unexpected LOGIN challenge %q", fromServer)
}

func isLocalhost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}
