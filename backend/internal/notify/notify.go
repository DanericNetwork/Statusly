// Package notify tells people that something happened, such as a monitor
// going down: each channel type (a generic webhook, email, Discord, Slack
// and so on) is a Notifier in Go code, registered by name in a Registry. A
// channel stores its type's name and a JSON config that only that type's
// Notifier understands.
//
// An Event is what happened; Render turns it into a Message in the site's
// language, which a Notifier sends. The package imports no database code,
// so the agent binary can send alerts with the same code when it can't
// reach the master. The email type sends through the SMTP settings it is
// given: the master's, or the copy an agent gets from the master.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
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
	// MaintenanceStarted: a maintenance window that asks for it started.
	MaintenanceStarted Kind = "maintenance_started"
	// MaintenanceEnded: such a window ended.
	MaintenanceEnded Kind = "maintenance_ended"
	// AgentOffline: an agent stopped calling the master.
	AgentOffline Kind = "agent_offline"
	// AgentOnline: an offline agent called the master again.
	AgentOnline Kind = "agent_online"
	// AgentOfflineHostReachable: an agent stopped calling the master, but
	// the check of its host from outside still reaches it: the agent
	// process or its outbound network failed.
	AgentOfflineHostReachable Kind = "agent_offline_host_reachable"
	// AgentOfflineHostUnreachable: an agent stopped calling the master,
	// and the check of its host from outside doesn't reach it either: the
	// server is probably down.
	AgentOfflineHostUnreachable Kind = "agent_offline_host_unreachable"
	// MasterUnreachable: an agent that may alert itself lost the master;
	// it sends this itself, and the alerts of its monitors after it.
	MasterUnreachable Kind = "master_unreachable"
	// MasterReachable: such an agent reaches the master again.
	MasterReachable Kind = "master_reachable"
	// ExportFailed: a scheduled export failed; Reason says why. It goes to
	// the default channels.
	ExportFailed Kind = "export_failed"
	// ServerAlert: a value of a server monitor's server has been past its
	// threshold for the time its alert setting asks; Breach says which.
	ServerAlert Kind = "server_alert"
	// ServerAlertResolved: the breach of a ServerAlert ended.
	ServerAlertResolved Kind = "server_alert_resolved"
	// ServerRebooted: a server monitor's server restarted.
	ServerRebooted Kind = "server_rebooted"
)

// Event is what happened. It is stored in the notifications outbox as
// JSON, so it holds everything the message needs: a monitor renamed or
// deleted since still gets the message it had.
type Event struct {
	Kind Kind      `json:"kind"`
	At   time.Time `json:"at"`
	// Monitor is the monitor the event is about, if any.
	Monitor *Monitor `json:"monitor,omitempty"`
	// Maintenance is the maintenance window the event is about, if any.
	Maintenance *Maintenance `json:"maintenance,omitempty"`
	// Agent is the agent the event is about, if any.
	Agent *Agent `json:"agent,omitempty"`
	// Reason says why a monitor went down (its last check's message), or
	// why a scheduled export failed.
	Reason string `json:"reason,omitempty"`
	// DowntimeSeconds is how long a monitor that came back up was down.
	DowntimeSeconds int64 `json:"downtime_seconds,omitempty"`
	// Locations says from where a monitor that runs from several
	// locations is down; nil for a monitor with one.
	Locations *Locations `json:"locations,omitempty"`
	// SeenFrom names the agent that sent a monitor's alert itself, while
	// it couldn't reach the master, of a monitor that runs from more
	// locations than that agent: the alert is that agent's view only.
	SeenFrom string `json:"seen_from,omitempty"`
	// OfflineSeconds is how long an agent that came back was offline.
	OfflineSeconds int64 `json:"offline_seconds,omitempty"`
	// Host is what the check of an agent's host saw while the agent was
	// offline: HostReachable, HostUnreachable, or "" when it had none.
	Host string `json:"host,omitempty"`
	// Breach is the value a server alert is about, for ServerAlert and
	// ServerAlertResolved.
	Breach *Breach `json:"breach,omitempty"`
	// BreachSeconds is how long that value has been past its threshold:
	// up to the alert, or in all for ServerAlertResolved.
	BreachSeconds int64 `json:"breach_seconds,omitempty"`
	// UptimeSeconds is how long a restarted server has been up again.
	UptimeSeconds int64 `json:"uptime_seconds,omitempty"`
}

// The metrics of a Breach.
const (
	MetricCPU    = "cpu"
	MetricMemory = "memory"
	MetricSwap   = "swap"
	MetricLoad   = "load"
	MetricDisk   = "disk"
)

// Breach is a server's value past its threshold: a percentage of CPU,
// memory, swap or a disk (Mount names which), or the 1-minute load
// average.
type Breach struct {
	Metric    string  `json:"metric"`
	Mount     string  `json:"mount,omitempty"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// value prints the breach's value, such as "95%" or "7.20".
func (b Breach) value() string {
	if b.Metric == MetricLoad {
		return strconv.FormatFloat(b.Value, 'f', 2, 64)
	}
	return strconv.FormatFloat(math.Round(b.Value), 'f', 0, 64) + "%"
}

// threshold prints the breach's threshold as it was set, such as "92.5%".
func (b Breach) threshold() string {
	s := strconv.FormatFloat(b.Threshold, 'f', -1, 64)
	if b.Metric == MetricLoad {
		return s
	}
	return s + "%"
}

// What the check of an offline agent's host saw, in Event.Host.
const (
	HostReachable   = "reachable"
	HostUnreachable = "unreachable"
)

// Locations are the locations a monitor is down from: the names of those
// that are down, out of Total that count.
type Locations struct {
	Down  []string `json:"down"`
	Total int      `json:"total"`
}

// Monitor names the monitor of an event.
type Monitor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Maintenance names the maintenance window of an event.
type Maintenance struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// Agent names the agent of an event.
type Agent struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Message is an event rendered for people, ready for a channel.
type Message struct {
	Event       Kind
	Monitor     *Monitor
	Maintenance *Maintenance
	Agent       *Agent
	// Status is the monitor's new status ("down" or "up"), or "" for an
	// event that isn't about a monitor.
	Status string
	// Text is one line in the site's language, such as "API is down:
	// connection refused".
	Text     string
	Reason   string
	Downtime time.Duration
	Time     time.Time
	// URL links to the monitor's page, the maintenance page for a
	// maintenance window, or the site. It is "" when the site's public URL
	// is not set.
	URL string
	// DowntimeText says how long a monitor that came back up was down,
	// such as "Downtime: 2 hours 5 minutes"; "" for other events.
	DowntimeText string
	// LinkText labels a link to the monitor's page, such as "Open the
	// monitor"; "" when the message has no monitor or no URL.
	LinkText string
	// Breach is the value of a server alert, nil for other events.
	Breach *Breach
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
		Event:       ev.Kind,
		Monitor:     ev.Monitor,
		Maintenance: ev.Maintenance,
		Agent:       ev.Agent,
		Reason:      ev.Reason,
		Downtime:    time.Duration(ev.DowntimeSeconds) * time.Second,
		Time:        ev.At,
		URL:         link(site.PublicURL, ev),
		Breach:      ev.Breach,
	}
	name := ""
	if ev.Monitor != nil {
		name = ev.Monitor.Name
	}
	switch ev.Kind {
	case MonitorDown:
		msg.Status = "down"
		switch l := ev.Locations; {
		case ev.SeenFrom != "" && ev.Reason == "":
			msg.Text = fmt.Sprintf(t.downSeenFrom, name, ev.SeenFrom)
		case ev.SeenFrom != "":
			msg.Text = fmt.Sprintf(t.downSeenFromReason, name, ev.SeenFrom, ev.Reason)
		case l != nil && ev.Reason == "":
			msg.Text = fmt.Sprintf(t.downFrom, name, len(l.Down), l.Total, strings.Join(l.Down, ", "))
		case l != nil:
			msg.Text = fmt.Sprintf(t.downFromReason, name, len(l.Down), l.Total, strings.Join(l.Down, ", "), ev.Reason)
		case ev.Reason == "":
			msg.Text = fmt.Sprintf(t.down, name)
		default:
			msg.Text = fmt.Sprintf(t.downReason, name, ev.Reason)
		}
	case MonitorUp:
		msg.Status = "up"
		if ev.SeenFrom != "" {
			msg.Text = fmt.Sprintf(t.upSeenFrom, name, ev.SeenFrom, t.duration(msg.Downtime))
		} else {
			msg.Text = fmt.Sprintf(t.up, name, t.duration(msg.Downtime))
		}
		msg.DowntimeText = fmt.Sprintf(t.downtime, t.duration(msg.Downtime))
	case Test:
		msg.Text = fmt.Sprintf(t.test, site.Name)
	case MaintenanceStarted, MaintenanceEnded:
		title, text := "", t.maintenanceStarted
		if ev.Maintenance != nil {
			title = ev.Maintenance.Title
		}
		if ev.Kind == MaintenanceEnded {
			text = t.maintenanceEnded
		}
		msg.Text = fmt.Sprintf(text, title)
	case AgentOffline, MasterUnreachable, MasterReachable, AgentOfflineHostReachable:
		text := map[Kind]string{
			AgentOffline: t.agentOffline, MasterUnreachable: t.masterUnreachable,
			MasterReachable: t.masterReachable, AgentOfflineHostReachable: t.hostReachable,
		}[ev.Kind]
		msg.Text = fmt.Sprintf(text, agentName(ev))
	case AgentOfflineHostUnreachable:
		if ev.Reason == "" {
			msg.Text = fmt.Sprintf(t.hostUnreachable, agentName(ev))
		} else {
			msg.Text = fmt.Sprintf(t.hostUnreachableReason, agentName(ev), ev.Reason)
		}
	case ExportFailed:
		msg.Text = fmt.Sprintf(t.exportFailed, ev.Reason)
	case ServerAlert, ServerAlertResolved:
		msg.Text = serverText(t, ev, name)
	case ServerRebooted:
		msg.Text = fmt.Sprintf(t.serverRebooted, name, t.duration(time.Duration(ev.UptimeSeconds)*time.Second))
	case AgentOnline:
		msg.Text = fmt.Sprintf(t.agentOnline, agentName(ev))
		if ev.OfflineSeconds > 0 {
			offline := time.Duration(ev.OfflineSeconds) * time.Second
			msg.Text = fmt.Sprintf(t.agentOnlineAfter, agentName(ev), t.duration(offline))
		}
		switch ev.Host {
		case HostReachable:
			msg.Text += " " + t.hostStayedReachable
		case HostUnreachable:
			msg.Text += " " + t.hostWasUnreachable
		}
	default:
		msg.Text = string(ev.Kind)
	}
	if ev.Monitor != nil && msg.URL != "" {
		msg.LinkText = t.openMonitor
	}
	return msg
}

// agentName is the name of the event's agent, or "".
func agentName(ev Event) string {
	if ev.Agent == nil {
		return ""
	}
	return ev.Agent.Name
}

// serverText is the text of a server alert or of its end.
func serverText(t texts, ev Event, name string) string {
	if ev.Breach == nil {
		return string(ev.Kind)
	}
	b := *ev.Breach
	lasted := time.Duration(ev.BreachSeconds) * time.Second
	if ev.Kind == ServerAlertResolved {
		metric := t.serverNames[b.Metric]
		if b.Metric == MetricDisk {
			metric = fmt.Sprintf(metric, b.Mount)
		}
		return fmt.Sprintf(t.serverBack, name, metric, b.threshold(), t.duration(lasted))
	}
	var text string
	switch b.Metric {
	case MetricDisk:
		text = fmt.Sprintf(t.serverDisk, name, b.Mount, b.value(), b.threshold())
	default:
		text = fmt.Sprintf(t.serverValue[b.Metric], name, b.value(), b.threshold())
	}
	if lasted > 0 {
		text += " " + fmt.Sprintf(t.serverOver, t.duration(lasted))
	}
	return text
}

// link is the page of the event's monitor, the maintenance page for a
// maintenance window, the agents page for an agent, the transfer page for
// a scheduled export, or the site.
func link(publicURL string, ev Event) string {
	if publicURL == "" {
		return ""
	}
	var u string
	var err error
	switch {
	case ev.Monitor != nil:
		// The joined element is a number, so it can't walk out of the path.
		u, err = url.JoinPath(publicURL, "monitors", strconv.FormatInt(ev.Monitor.ID, 10)) //nolint:gosec // G125: see above
	case ev.Maintenance != nil:
		u, err = url.JoinPath(publicURL, "maintenance")
	case ev.Agent != nil:
		u, err = url.JoinPath(publicURL, "admin", "agents")
	case ev.Kind == ExportFailed:
		u, err = url.JoinPath(publicURL, "admin", "transfer")
	default:
		return publicURL
	}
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
