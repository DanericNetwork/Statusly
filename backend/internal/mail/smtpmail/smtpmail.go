// Package smtpmail renders mail from the templates and sends it over SMTP
// with the settings it is given. It imports no database code, so the agent
// can send email alerts too, with the copy of the settings the master
// syncs to it.
//
// Mail is rendered from the templates in templates/: a text and an HTML
// part, in the given language. The From display name is the site name.
package smtpmail

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"time"
)

// ErrNotConfigured means the SMTP server or the From address is not set.
var ErrNotConfigured = errors.New("email is not set up: fill in the SMTP server and the From address")

// Content is a rendered mail without its recipient.
type Content struct {
	Subject string
	Text    string
	HTML    string
}

// Settings is one send's SMTP server and site.
type Settings struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	// Security is how the connection is encrypted: "starttls", "tls" or
	// "none".
	Security string
	// SiteName is the From display name; SiteName and PublicURL are
	// .Site in the templates.
	SiteName  string
	PublicURL string
	// Language is the templates' language; others fall back to English.
	Language string
	// Roots are the CAs the server's certificate must chain to. Nil means
	// the system's; tests trust their own.
	Roots *x509.CertPool
}

// Configured reports whether email is set up: an SMTP server and a From
// address. Without them nothing can be sent.
func (s Settings) Configured() bool { return s.Host != "" && s.From != "" }

// Render renders the template name in s.Language.
func (s Settings) Render(name string, data any) (Content, error) {
	return render(name, s.Language, site{Name: s.SiteName, URL: s.PublicURL}, data)
}

// Send sends one mail at once over SMTP to every address in to. It is one
// SMTP transaction with every address in the To header, so a refused
// address fails the whole send and nobody gets the mail twice when it is
// tried again.
func (s Settings) Send(ctx context.Context, to []string, c Content) error {
	if !s.Configured() {
		return ErrNotConfigured
	}
	if err := recipients(to); err != nil {
		return err
	}
	from := mail.Address{Name: s.SiteName, Address: s.From}
	msg, err := buildMessage(from, to, c, time.Now())
	if err != nil {
		return err
	}
	return s.server().send(ctx, s.From, to, msg)
}

func (s Settings) server() server {
	helo := "localhost"
	if u, err := url.Parse(s.PublicURL); err == nil && u.Hostname() != "" {
		helo = u.Hostname()
	}
	return server{
		host:     s.Host,
		port:     s.Port,
		username: s.Username,
		password: s.Password,
		from:     s.From,
		security: s.Security,
		helo:     helo,
		roots:    s.Roots,
	}
}

// CheckAddress checks that to is a bare email address, without a name.
func CheckAddress(to string) error {
	a, err := mail.ParseAddress(to)
	if err != nil || a.Address != to {
		return fmt.Errorf("mail: %q is not an email address", to)
	}
	return nil
}

// recipients checks a list of bare addresses, of which there is at least
// one.
func recipients(to []string) error {
	if len(to) == 0 {
		return errors.New("mail: no recipients")
	}
	for _, addr := range to {
		if err := CheckAddress(addr); err != nil {
			return err
		}
	}
	return nil
}
