// Package ntfy publishes notifications to a topic on an ntfy server
// (https://ntfy.sh or a self-hosted one), as JSON to the server's root:
//
//	{
//	  "topic": "statusly-alerts",
//	  "title": "API",                            // the monitor's name; left out for a test
//	  "message": "API is down: status 500",
//	  "priority": 4,                             // the config's priority for the event
//	  "tags": ["red_circle", "prod"],            // red or green for down and up, then the config's
//	  "click": "https://status.example.com/monitors/1" // the config's click URL, else the link; left out when unknown
//	}
//
// With a token the request carries "Authorization: Bearer <token>", with a
// username and password basic auth.
package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "ntfy"

// timeout bounds one send, so a slow server can't hold up others.
const timeout = 10 * time.Second

// The tags that mark a monitor's new status, as emoji.
const (
	tagDown = "red_circle"
	tagUp   = "green_circle"
)

// Notifier publishes to ntfy. It is safe for concurrent use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{userAgent: "Statusly/" + version, client: notify.HTTPClient(timeout)}
}

// Validate checks an ntfy config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted.
func (n *Notifier) Secrets() []string { return []string{"token", "password"} }

// message is the JSON body of a publish request.
type message struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Priority int      `json:"priority"`
	Tags     []string `json:"tags,omitempty"`
	Click    string   `json:"click,omitempty"`
}

// body builds the request body for a message.
func body(cfg Config, msg notify.Message) message {
	m := message{Topic: cfg.Topic, Message: msg.Text, Priority: defaultPriority, Click: msg.URL}
	if msg.Monitor != nil {
		m.Title = msg.Monitor.Name
	}
	switch msg.Status {
	case "down":
		m.Priority = priority(cfg.DownPriority, highPriority)
		m.Tags = append(m.Tags, tagDown)
	case "up":
		m.Priority = priority(cfg.UpPriority, defaultPriority)
		m.Tags = append(m.Tags, tagUp)
	}
	m.Tags = append(m.Tags, cfg.Tags...)
	if cfg.Click != "" {
		m.Click = cfg.Click
	}
	return m
}

func priority(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

// endpoint is where messages are published: the server's root.
func endpoint(cfg Config) string {
	server := cfg.Server
	if server == "" {
		server = DefaultServer
	}
	return strings.TrimRight(server, "/") + "/"
}

// Send publishes the message.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(body(cfg, msg))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(cfg), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Content-Type", "application/json")
	switch {
	case cfg.Token != "":
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	case cfg.Username != "":
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}

	res, err := n.client.Do(req)
	if err != nil {
		return errors.New(notify.RequestError(ctx, err, timeout))
	}
	defer res.Body.Close()
	answer := notify.ReadAnswer(res)
	if res.StatusCode >= 200 && res.StatusCode <= 299 {
		return nil
	}
	return errors.New(notify.StatusError(res.StatusCode, reason(answer)))
}

// reason is what an error answer says went wrong, such as "unauthorized"
// from {"code": 40101, "http": 401, "error": "unauthorized", "link": "…"},
// or the answer itself when it isn't ntfy's JSON.
func reason(body []byte) []byte {
	var a struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &a) == nil && a.Error != "" {
		return []byte(a.Error)
	}
	return body
}
