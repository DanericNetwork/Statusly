// Package email sends notifications as mail, through the SMTP settings it is
// given: the master's from setup, or the copy an agent gets from the master.
// Each alert is one mail to every address in the channel's config,
// rendered from the "alert" templates of smtpmail (a text and an HTML
// part, in the site's language), with a subject such as "[Down] API" or
// "[Up] API" and a link to the monitor's page.
//
// A new email channel is refused until email is set up (an SMTP server and
// a From address). A channel made before then keeps trying: its sends fail
// with the reason, and are retried, until the settings are back.
package email

import (
	"context"
	"encoding/json"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "email"

// alertTemplate is the mail template of an alert.
const alertTemplate = "alert"

// timeLayout shows when an event happened, the same in every language.
const timeLayout = "2006-01-02 15:04 MST"

// Mailer renders and sends mail: the master's *mail.Mailer, or an agent's
// smtpmail.Settings.
type Mailer interface {
	Configured() bool
	Render(name string, data any) (smtpmail.Content, error)
	Send(ctx context.Context, to []string, c smtpmail.Content) error
}

// An agent sends straight through its copy of the settings.
var _ Mailer = smtpmail.Settings{}

// Notifier sends alerts by email. It is safe for concurrent use.
type Notifier struct {
	mailer Mailer
	// timeZone names the site's time zone, such as "Europe/Amsterdam",
	// read for every mail so a change applies at once.
	timeZone func() string
}

// New returns the notifier.
func New(m Mailer, timeZone func() string) *Notifier {
	return &Notifier{mailer: m, timeZone: timeZone}
}

// Validate checks an email config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Available reports whether email is set up.
func (n *Notifier) Available() error {
	if !n.mailer.Configured() {
		return smtpmail.ErrNotConfigured
	}
	return nil
}

// alert is the data of the alert template.
type alert struct {
	// Event is the event's kind, such as "test".
	Event string
	// Status is "down", "up", or "" for an event that isn't about a
	// monitor.
	Status string
	// Monitor is the monitor's name, or "".
	Monitor string
	Text    string
	// Time is when the event happened, in the site's time zone.
	Time string
	// URL is the monitor's page, or "" when the public URL isn't set.
	URL string
}

// Send mails the message to the channel's addresses.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	data := alert{
		Event:  string(msg.Event),
		Status: msg.Status,
		Text:   msg.Text,
		Time:   msg.Time.In(n.location()).Format(timeLayout),
		URL:    msg.URL,
	}
	if msg.Monitor != nil {
		data.Monitor = msg.Monitor.Name
	}
	c, err := n.mailer.Render(alertTemplate, data)
	if err != nil {
		return err
	}
	return n.mailer.Send(ctx, cfg.To, c)
}

// location is the site's time zone, or UTC if it can't be loaded. The
// settings only take valid names, so that is a fallback that doesn't
// happen.
func (n *Notifier) location() *time.Location {
	loc, err := time.LoadLocation(n.timeZone())
	if err != nil {
		return time.UTC
	}
	return loc
}
