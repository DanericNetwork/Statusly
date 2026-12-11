// Package discord sends notifications to a Discord channel through one of
// its webhooks, as a message with one embed:
//
//	{
//	  "username": "Statusly",                   // left out when not set
//	  "content": "<@&123>",                      // the mention; left out without one
//	  "allowed_mentions": {"parse": [], "roles": ["123"]},
//	  "embeds": [{
//	    "title": "API",                          // the monitor's name; the text for a test
//	    "description": "API is down: status 500", // the text; left out for a test
//	    "url": "https://status.example.com/monitors/1", // left out when unknown
//	    "color": 15548997,                       // red when down, green when up, blurple otherwise
//	    "timestamp": "2026-01-02T03:04:05Z"
//	  }]
//	}
//
// Only content can notify people, and allowed_mentions limits it to the
// configured mention. The embed holds the monitor's name and the check's
// message, which notify no one even when they look like "@everyone".
//
// A 429 answer is Discord's rate limit. Send waits its retry_after and
// tries again when that fits in the time it has; otherwise it fails with a
// notify.RetryAfterError, so the outbox waits at least that long.
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "discord"

const (
	// timeout bounds one request, so a slow answer can't hold up others.
	timeout = 10 * time.Second
	// maxTries is how many requests one send makes when Discord keeps
	// answering 429.
	maxTries = 3
	// maxWait is the longest rate limit Send waits out itself. A longer
	// one fails the send, and the outbox tries again later.
	maxWait = 5 * time.Second
	// unknownWait is the wait after a 429 that doesn't say how long.
	unknownWait = time.Second
)

// Discord's limits on an embed.
const (
	maxTitle       = 256
	maxDescription = 4096
)

// The embed colours: Discord's own red, green and blurple.
const (
	colorDown  = 0xED4245
	colorUp    = 0x57F287
	colorOther = 0x5865F2
)

// Notifier posts to Discord webhooks. It is safe for concurrent use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{userAgent: "Statusly/" + version, client: notify.HTTPClient(timeout)}
}

// Validate checks a Discord config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted: the URL holds the
// webhook's token.
func (n *Notifier) Secrets() []string { return []string{"url"} }

// message is the JSON body of a webhook request.
type message struct {
	Username        string          `json:"username,omitempty"`
	Content         string          `json:"content,omitempty"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
	Embeds          []embed         `json:"embeds"`
}

type allowedMentions struct {
	// Parse must not be null: Discord would then parse every mention.
	Parse []string `json:"parse"`
	Roles []string `json:"roles,omitempty"`
}

type embed struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	Color       int    `json:"color"`
	Timestamp   string `json:"timestamp"`
}

// body builds the request body for a message.
func body(cfg Config, msg notify.Message) message {
	m := message{
		Username:        cfg.Username,
		AllowedMentions: allowedMentions{Parse: []string{}},
	}
	switch cfg.Mention {
	case "":
	case Here:
		m.Content = Here
		m.AllowedMentions.Parse = []string{"everyone"} // covers @here
	default:
		m.Content = "<@&" + cfg.Mention + ">"
		m.AllowedMentions.Roles = []string{cfg.Mention}
	}

	e := embed{URL: msg.URL, Color: colorOther, Timestamp: msg.Time.UTC().Format(time.RFC3339)}
	switch msg.Status {
	case "down":
		e.Color = colorDown
	case "up":
		e.Color = colorUp
	}
	if msg.Monitor != nil {
		e.Title = clip(msg.Monitor.Name, maxTitle)
		e.Description = clip(msg.Text, maxDescription)
	} else {
		// A test has no monitor; its text is short enough for a title,
		// which can link to the site.
		e.Title = clip(msg.Text, maxTitle)
	}
	m.Embeds = []embed{e}
	return m
}

// encode is json.Marshal without escaping <, > and &, so a role mention
// reads as "<@&123>" on the wire too.
func encode(m message) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// clip shortens s to at most n characters.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Send posts the message.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	payload, err := encode(body(cfg, msg))
	if err != nil {
		return err
	}
	for try := 1; ; try++ {
		wait, err := n.post(ctx, cfg.URL, payload)
		if wait == 0 {
			return err
		}
		if try == maxTries || !fits(ctx, wait) {
			return &notify.RetryAfterError{After: wait, Err: err}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return &notify.RetryAfterError{After: wait, Err: err}
		case <-t.C:
		}
	}
}

// fits reports whether a rate limit is short enough to wait out within
// ctx, with time left for the request after it.
func fits(ctx context.Context, wait time.Duration) bool {
	if wait > maxWait {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > wait+time.Second
}

// post makes one request. A 429 returns how long Discord asks to wait,
// with the error; anything else returns a wait of 0.
func (n *Notifier) post(ctx context.Context, url string, payload []byte) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		// The error would repeat the URL, and with it the token.
		return 0, errors.New("invalid webhook URL")
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Content-Type", "application/json")

	res, err := n.client.Do(req)
	if err != nil {
		return 0, errors.New(notify.RequestError(ctx, err, timeout))
	}
	defer res.Body.Close()
	answer := notify.ReadAnswer(res)
	switch {
	case res.StatusCode >= 200 && res.StatusCode <= 299:
		return 0, nil
	case res.StatusCode == http.StatusTooManyRequests:
		wait := retryAfter(res.Header, answer)
		return wait, fmt.Errorf("status 429: rate limited by Discord, retry after %s", wait)
	default:
		return 0, errors.New(notify.StatusError(res.StatusCode, reason(answer)))
	}
}

// answer is the JSON of an error answer, such as {"message": "Unknown
// Webhook", "code": 10015}, or of a 429: {"message": "You are being rate
// limited.", "retry_after": 0.5, "global": false}.
type answer struct {
	Message    string   `json:"message"`
	RetryAfter *float64 `json:"retry_after"`
}

// reason is what an error answer says went wrong: its message, or the
// answer itself when it isn't Discord's JSON.
func reason(body []byte) []byte {
	var a answer
	if json.Unmarshal(body, &a) == nil && a.Message != "" {
		return []byte(a.Message)
	}
	return body
}

// retryAfter is how long a 429 asks to wait: retry_after in the body, in
// seconds, else the Retry-After header; at least a millisecond, at most a
// day.
func retryAfter(h http.Header, body []byte) time.Duration {
	secs := 0.0
	var a answer
	if json.Unmarshal(body, &a) == nil && a.RetryAfter != nil {
		secs = *a.RetryAfter
	} else if v, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil {
		secs = v
	}
	if !(secs > 0) { // also NaN
		return unknownWait
	}
	d := time.Duration(min(secs, 86400) * float64(time.Second))
	return max(d.Round(time.Millisecond), time.Millisecond)
}
