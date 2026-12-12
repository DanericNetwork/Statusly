package smtpmail

import (
	"bytes"
	"context"
	"net/mail"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail/smtptest"
)

func TestBuildMessage(t *testing.T) {
	from := mail.Address{Name: "Statüsly <ops>", Address: "status@example.com"}
	c := Content{
		Subject: "Down:\r\nBcc: evil@example.com",
		Text:    "Line one\nLine two with a long tail " + strings.Repeat("x", 100),
		HTML:    "<p>Hallo wereld</p>",
	}
	raw, err := buildMessage(from, []string{"admin@example.com", "ops@example.com"}, c, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	p := smtptest.Parse(t, raw)
	if to, err := p.Header.AddressList("To"); err != nil || len(to) != 2 || to[0].Address != "admin@example.com" || to[1].Address != "ops@example.com" {
		t.Errorf("To %q: %v, %v", p.Header.Get("To"), to, err)
	}
	if got, err := p.Header.AddressList("From"); err != nil || got[0].Name != from.Name || got[0].Address != from.Address {
		t.Errorf("From %q: %v, %v", p.Header.Get("From"), got, err)
	}
	if p.Header.Get("Bcc") != "" || p.Subject != "Down: Bcc: evil@example.com" {
		t.Errorf("subject %q, Bcc %q: a newline in the subject made a header", p.Subject, p.Header.Get("Bcc"))
	}
	if p.ContentType != "multipart/alternative" || p.Text != strings.ReplaceAll(c.Text, "\n", "\r\n") || p.HTML != c.HTML {
		t.Errorf("parts %q: text %q, html %q", p.ContentType, p.Text, p.HTML)
	}
	if id := p.Header.Get("Message-ID"); !strings.HasSuffix(id, "@example.com>") {
		t.Errorf("Message-ID %q", id)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Errorf("line of %d bytes: SMTP allows 998", len(line))
		}
	}
}

func TestRender(t *testing.T) {
	s := site{Name: `Acme <b>status</b>`, URL: "https://status.example.com"}
	for _, tt := range []struct{ lang, subject string }{
		{"en", "Test mail from Acme <b>status</b>"},
		{"nl", "Testmail van Acme <b>status</b>"},
		{"de", "Testmail von Acme <b>status</b>"},
		{"fr", "Test mail from Acme <b>status</b>"}, // no French: English
	} {
		t.Run(tt.lang, func(t *testing.T) {
			c, err := render("test", tt.lang, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.Subject != tt.subject {
				t.Errorf("subject %q, want %q", c.Subject, tt.subject)
			}
			if !strings.Contains(c.Text, "\n-- \n") || !strings.HasSuffix(c.Text, s.URL+"\n") || strings.Contains(c.Text, "&lt;") {
				t.Errorf("text %q", c.Text)
			}
			if strings.Contains(c.HTML, "<b>status") || !strings.Contains(c.HTML, "Acme &lt;b&gt;status") || !strings.Contains(c.HTML, `href="https://status.example.com"`) {
				t.Errorf("the HTML doesn't escape the site name or lacks the link:\n%s", c.HTML)
			}
		})
	}
	if _, err := render("nope", "en", s, nil); err == nil {
		t.Error("an unknown template rendered")
	}
}

func TestSend(t *testing.T) {
	msg := []byte("Subject: hi\r\n\r\nhello\r\n")
	tests := []struct {
		name     string
		fake     smtptest.Server
		security string
		user     string
		pass     string
		wantErr  string
	}{
		{name: "plain, no sign-in", security: "none"},
		{name: "plain, PLAIN to localhost", fake: smtptest.Server{Mechs: "PLAIN", User: "u", Pass: "p"}, security: "none", user: "u", pass: "p"},
		{name: "starttls", fake: smtptest.Server{StartTLS: true, Mechs: "PLAIN LOGIN", User: "u", Pass: "p"}, security: "starttls", user: "u", pass: "p"},
		{name: "starttls, LOGIN only", fake: smtptest.Server{StartTLS: true, Mechs: "LOGIN", User: "u", Pass: "p"}, security: "starttls", user: "u", pass: "p"},
		{name: "implicit tls", fake: smtptest.Server{Implicit: true, Mechs: "PLAIN", User: "u", Pass: "p"}, security: "tls", user: "u", pass: "p"},
		{name: "wrong password", fake: smtptest.Server{StartTLS: true, Mechs: "PLAIN", User: "u", Pass: "p"}, security: "starttls", user: "u", pass: "nope", wantErr: "sign in as u: 535 "}, // Go 1.27 quotes the server's text after the code; Go 1.26 doesn't,
		{name: "no STARTTLS offered", security: "starttls", wantErr: "the server doesn't offer STARTTLS"},
		{name: "tls to a plain server", security: "tls", wantErr: "connect to 127.0.0.1:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			f.Start(t, 0)
			s := server{host: "127.0.0.1", port: f.Port, username: tt.user, password: tt.pass, security: tt.security, helo: "status.example.com", roots: smtptest.Roots}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := s.send(ctx, "status@example.com", []string{"admin@example.com"}, msg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("send = %v, want an error with %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := f.Next(time.Second)
			if !ok || got.From != "status@example.com" || !slices.Equal(got.To, []string{"admin@example.com"}) || !bytes.Contains(got.Data, []byte("hello")) {
				t.Errorf("received %+v, %v", got, ok)
			}
		})
	}
}

// A mail to several addresses is one transaction, so one refused address
// stops it for all of them: a retry then sends nobody a second copy.
func TestSendToSeveral(t *testing.T) {
	f := (&smtptest.Server{Refuse: "gone@example.com"}).Start(t, 0)
	s := server{host: "127.0.0.1", port: f.Port, security: "none", helo: "localhost"}
	msg := []byte("Subject: hi\r\n\r\nhello\r\n")
	to := []string{"ann@example.com", "bob@example.com"}
	if err := s.send(t.Context(), "status@example.com", to, msg); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.Next(time.Second); !ok || !slices.Equal(got.To, to) {
		t.Fatalf("received %+v, %v", got, ok)
	}

	err := s.send(t.Context(), "status@example.com", []string{"ann@example.com", "gone@example.com"}, msg)
	if err == nil || !strings.Contains(err.Error(), "RCPT TO gone@example.com: 550") {
		t.Fatalf("send with a refused address = %v", err)
	}
	if got, ok := f.Next(100 * time.Millisecond); ok {
		t.Errorf("a refused address still let a mail through: %+v", got)
	}
}

func TestSendToNothing(t *testing.T) {
	s := server{host: "127.0.0.1", port: smtptest.FreePort(t), security: "none", helo: "localhost"}
	err := s.send(t.Context(), "a@example.com", []string{"b@example.com"}, nil)
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("send = %v", err)
	}
}
