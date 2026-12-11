// Package slack sends notifications to a Slack channel through an incoming
// webhook, as a Block Kit message:
//
//	{
//	  "text": "🔴 API is down: status 500",          // the push notification's text
//	  "blocks": [
//	    {"type": "header", "text": {"type": "plain_text", "text": "🔴 API"}},
//	    {"type": "section", "text": {"type": "plain_text", "text": "API is down: status 500"}},
//	    {"type": "context", "elements": [{"type": "plain_text", "text": "Downtime: 2 minutes"}]}, // up only
//	    {"type": "actions", "elements": [{"type": "button", "text": {"type": "plain_text", "text": "Open the monitor"},
//	      "url": "https://status.example.com/monitors/1"}]}  // left out without a link
//	  ]
//	}
//
// The emoji is 🔴 for down, 🟢 for up and 🔔 otherwise. A test has no
// header: its section holds the emoji and the text.
//
// The blocks are plain text, so a monitor name or a reason such as
// "<!channel>" notifies no one. text is mrkdwn, so there &, < and > are
// escaped.
//
// A 429 answer is Slack's rate limit. Send waits its Retry-After and tries
// again when that fits in the time it has; otherwise it fails with a
// notify.RetryAfterError, so the outbox waits at least that long.
package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "slack"

const (
	// timeout bounds one request, so a slow answer can't hold up others.
	timeout = 10 * time.Second
	// maxTries is how many requests one send makes when Slack keeps
	// answering 429.
	maxTries = 3
	// maxWait is the longest rate limit Send waits out itself. A longer
	// one fails the send, and the outbox tries again later.
	maxWait = 5 * time.Second
)

// Slack's limits on the blocks used.
const (
	maxHeader     = 150
	maxText       = 3000
	maxButtonText = 75
	maxButtonURL  = 3000
)

// The status emoji.
const (
	emojiDown  = "🔴"
	emojiUp    = "🟢"
	emojiOther = "🔔"
)

// Notifier posts to Slack incoming webhooks. It is safe for concurrent
// use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{userAgent: "Statusly/" + version, client: notify.HTTPClient(timeout)}
}

// Validate checks a Slack config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted: the URL holds the
// webhook's token.
func (n *Notifier) Secrets() []string { return []string{"url"} }

// message is the JSON body of a webhook request.
type message struct {
	Text   string  `json:"text"`
	Blocks []block `json:"blocks"`
}

// block is one Block Kit block; each type uses some of the fields.
type block struct {
	Type string `json:"type"`
	Text *text  `json:"text,omitempty"`
	// Elements are *text in a context block and button in an actions
	// block.
	Elements []any `json:"elements,omitempty"`
}

type text struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type button struct {
	Type string `json:"type"`
	Text *text  `json:"text"`
	URL  string `json:"url"`
}

func plain(s string, n int) *text { return &text{Type: "plain_text", Text: clip(s, n)} }

// body builds the request body for a message.
func body(msg notify.Message) message {
	emoji := emojiOther
	switch msg.Status {
	case "down":
		emoji = emojiDown
	case "up":
		emoji = emojiUp
	}
	// Clipped before escaping, so no entity is cut in half.
	m := message{Text: escape(clip(emoji+" "+msg.Text, maxText))}
	if msg.Monitor != nil {
		m.Blocks = append(m.Blocks,
			block{Type: "header", Text: plain(emoji+" "+msg.Monitor.Name, maxHeader)},
			block{Type: "section", Text: plain(msg.Text, maxText)})
	} else {
		m.Blocks = append(m.Blocks, block{Type: "section", Text: plain(emoji+" "+msg.Text, maxText)})
	}
	if msg.DowntimeText != "" {
		m.Blocks = append(m.Blocks, block{Type: "context", Elements: []any{plain(msg.DowntimeText, maxText)}})
	}
	// A URL longer than Slack takes would refuse the whole message.
	if msg.LinkText != "" && len(msg.URL) <= maxButtonURL {
		m.Blocks = append(m.Blocks, block{Type: "actions", Elements: []any{
			button{Type: "button", Text: plain(msg.LinkText, maxButtonText), URL: msg.URL},
		}})
	}
	return m
}

// escape makes s safe in mrkdwn, where <…> is a link or a mention.
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// encode is json.Marshal without escaping <, > and &, so the body reads as
// the message does.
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
	payload, err := encode(body(msg))
	if err != nil {
		return err
	}
	return notify.RateLimit{Tries: maxTries, MaxWait: maxWait}.Do(ctx, func() (time.Duration, error) {
		return n.post(ctx, cfg.URL, payload)
	})
}

// post makes one request. A 429 returns how long Slack asks to wait, with
// the error; anything else returns a wait of 0. Slack answers "ok" to a
// post and a short code such as "no_service" or "invalid_blocks" to a
// refusal.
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
		wait := notify.RetryWait(notify.RetryAfterHeader(res.Header))
		return wait, fmt.Errorf("status 429: rate limited by Slack, retry after %s", wait)
	default:
		return 0, errors.New(notify.StatusError(res.StatusCode, answer))
	}
}
