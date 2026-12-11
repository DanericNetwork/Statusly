// Package gotify sends notifications to a Gotify server as messages of one
// of its applications, with a POST to <server>/message:
//
//	{
//	  "title": "API",                    // the monitor's name; left out for a test
//	  "message": "API is down: status 500",
//	  "priority": 8,                     // the config's priority for the event
//	  "extras": {                        // left out when there is no link
//	    "client::notification": {"click": {"url": "https://status.example.com/monitors/1"}}
//	  }
//	}
//
// The application's token goes in the X-Gotify-Key header, never in the
// URL, so it doesn't end up in a proxy's access log.
package gotify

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
const Type = "gotify"

// TokenHeader carries the application's token.
const TokenHeader = "X-Gotify-Key" //nolint:gosec // a header name, not a credential

// timeout bounds one send, so a slow server can't hold up others.
const timeout = 10 * time.Second

// Notifier sends to Gotify servers. It is safe for concurrent use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{userAgent: "Statusly/" + version, client: notify.HTTPClient(timeout)}
}

// Validate checks a Gotify config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted.
func (n *Notifier) Secrets() []string { return []string{"token"} }

// message is the JSON body of a request.
type message struct {
	Title    string  `json:"title,omitempty"`
	Message  string  `json:"message"`
	Priority int     `json:"priority"`
	Extras   *extras `json:"extras,omitempty"`
}

// extras are what Gotify's clients read besides the text: the address a
// tap on the notification opens.
type extras struct {
	Notification struct {
		Click struct {
			URL string `json:"url"`
		} `json:"click"`
	} `json:"client::notification"`
}

// body builds the request body for a message.
func body(cfg Config, msg notify.Message) message {
	m := message{Message: msg.Text, Priority: defaultPriority}
	if msg.Monitor != nil {
		m.Title = msg.Monitor.Name
	}
	switch msg.Status {
	case "down":
		m.Priority = priority(cfg.DownPriority, highPriority)
	case "up":
		m.Priority = priority(cfg.UpPriority, defaultPriority)
	}
	if msg.URL != "" {
		m.Extras = &extras{}
		m.Extras.Notification.Click.URL = msg.URL
	}
	return m
}

func priority(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

// Send posts the message.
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
	endpoint := strings.TrimRight(cfg.Server, "/") + "/message"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TokenHeader, cfg.Token)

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

// reason is what an error answer says went wrong, such as "you need to
// provide a valid access token or user credentials to access this api"
// from {"error": "Unauthorized", "errorCode": 401, "errorDescription":
// "…"}, or the answer itself when it isn't Gotify's JSON.
func reason(body []byte) []byte {
	var a struct {
		Error       string `json:"error"`
		Description string `json:"errorDescription"`
	}
	if json.Unmarshal(body, &a) != nil {
		return body
	}
	switch {
	case a.Description != "":
		return []byte(a.Description)
	case a.Error != "":
		return []byte(a.Error)
	}
	return body
}
