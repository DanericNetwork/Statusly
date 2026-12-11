// Package notify tells people that something happened, such as a monitor
// going down: each channel type (a generic webhook, email, Discord, Slack
// and so on) is a Notifier in Go code, registered by name in a Registry. A
// channel stores its type's name and a JSON config that only that type's
// Notifier understands.
//
// An Event is what happened; Render turns it into a Message in the site's
// language, which a Notifier sends. The package imports no database code,
// so the agent binary can send alerts with the same code when it can't
// reach the master. (The email type is the exception for now: it sends
// through the site's SMTP settings, which only the master has.)
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Kind is the kind of an event.
type Kind string

// The kinds of events.
const (
	// MonitorDown: a monitor went down, from up or from pending.
	MonitorDown Kind = "monitor_down"
	// MonitorUp: a monitor that was down is up again.
	MonitorUp Kind = "monitor_up"
	// Test: someone pressed a channel's test button.
	Test Kind = "test"
)

// Event is what happened. It is stored in the notifications outbox as
// JSON, so it holds everything the message needs: a monitor renamed or
// deleted since still gets the message it had.
type Event struct {
	Kind Kind      `json:"kind"`
	At   time.Time `json:"at"`
	// Monitor is the monitor the event is about, if any.
	Monitor *Monitor `json:"monitor,omitempty"`
	// Reason says why a monitor went down: its last check's message.
	Reason string `json:"reason,omitempty"`
	// DowntimeSeconds is how long a monitor that came back up was down.
	DowntimeSeconds int64 `json:"downtime_seconds,omitempty"`
}

// Monitor names the monitor of an event.
type Monitor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Message is an event rendered for people, ready for a channel.
type Message struct {
	Event   Kind
	Monitor *Monitor
	// Status is the monitor's new status ("down" or "up"), or "" for an
	// event that isn't about a monitor.
	Status string
	// Text is one line in the site's language, such as "API is down:
	// connection refused".
	Text     string
	Reason   string
	Downtime time.Duration
	Time     time.Time
	// URL links to the monitor's page, or to the site. It is "" when the
	// site's public URL is not set.
	URL string
	// DowntimeText says how long a monitor that came back up was down,
	// such as "Downtime: 2 hours 5 minutes"; "" for other events.
	DowntimeText string
	// LinkText labels a link to the monitor's page, such as "Open the
	// monitor"; "" when the message has no monitor or no URL.
	LinkText string
}

// Site is what Render needs to know about the site.
type Site struct {
	Name string
	// Language is "nl", "en" or "de"; anything else renders in English.
	Language string
	// PublicURL is the site's address, the base of the links.
	PublicURL string
}

// Render turns an event into a message in the site's language.
func Render(ev Event, site Site) Message {
	t := textsFor(site.Language)
	msg := Message{
		Event:    ev.Kind,
		Monitor:  ev.Monitor,
		Reason:   ev.Reason,
		Downtime: time.Duration(ev.DowntimeSeconds) * time.Second,
		Time:     ev.At,
		URL:      link(site.PublicURL, ev.Monitor),
	}
	name := ""
	if ev.Monitor != nil {
		name = ev.Monitor.Name
	}
	switch ev.Kind {
	case MonitorDown:
		msg.Status = "down"
		if ev.Reason == "" {
			msg.Text = fmt.Sprintf(t.down, name)
		} else {
			msg.Text = fmt.Sprintf(t.downReason, name, ev.Reason)
		}
	case MonitorUp:
		msg.Status = "up"
		msg.Text = fmt.Sprintf(t.up, name, t.duration(msg.Downtime))
		msg.DowntimeText = fmt.Sprintf(t.downtime, t.duration(msg.Downtime))
	case Test:
		msg.Text = fmt.Sprintf(t.test, site.Name)
	default:
		msg.Text = string(ev.Kind)
	}
	if ev.Monitor != nil && msg.URL != "" {
		msg.LinkText = t.openMonitor
	}
	return msg
}

// link is the page of the event's monitor, or the site without one.
func link(publicURL string, m *Monitor) string {
	if publicURL == "" {
		return ""
	}
	if m == nil {
		return publicURL
	}
	u, err := url.JoinPath(publicURL, "monitors", strconv.FormatInt(m.ID, 10))
	if err != nil {
		return publicURL
	}
	return u
}

// Notifier is one channel type.
type Notifier interface {
	// Validate checks a channel's config for this type. A problem with
	// one setting is a check.FieldErrors keyed by the setting's name in
	// the config; any other error is about the config as a whole.
	Validate(config json.RawMessage) error
	// Send delivers one message with a config that passed Validate. An
	// error is one short line that says what went wrong, such as
	// "status 500"; the message is tried again later.
	Send(ctx context.Context, config json.RawMessage, msg Message) error
}

// SecretHolder is implemented by a Notifier whose config holds secrets,
// such as a signing key. Secrets names them as dot-separated paths to
// string settings. They are stored encrypted and never returned (only a
// mask), and Send gets the config with the plain values.
type SecretHolder interface {
	Secrets() []string
}

// Availability is implemented by a Notifier that works only once something
// else is set up, such as email, which needs the site's SMTP settings. A new
// channel of such a type is refused while it isn't available; an existing
// one stays, and its sends fail until it is.
type Availability interface {
	// Available returns nil when the type can be used now, or an error
	// that says what is missing.
	Available() error
}

// Available returns nil when n can be used now, or what is missing.
func Available(n Notifier) error {
	if a, ok := n.(Availability); ok {
		return a.Available()
	}
	return nil
}

// Registry maps type names to their notifiers. It is filled once at start
// and only read after that, so it needs no lock.
type Registry struct {
	types map[string]Notifier
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{types: map[string]Notifier{}}
}

// Register adds a type. Types are fixed in code, so an empty or duplicate
// name is a programming error and panics.
func (r *Registry) Register(name string, n Notifier) {
	if name == "" {
		panic("notify: empty type name")
	}
	if _, dup := r.types[name]; dup {
		panic(fmt.Sprintf("notify: type %q registered twice", name))
	}
	r.types[name] = n
}

// Lookup returns the notifier for a type name.
func (r *Registry) Lookup(name string) (Notifier, bool) {
	n, ok := r.types[name]
	return n, ok
}

// Names returns the registered type names, sorted.
func (r *Registry) Names() []string {
	return slices.Sorted(maps.Keys(r.types))
}
