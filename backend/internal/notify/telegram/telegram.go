// Package telegram sends notifications to a Telegram chat through a bot,
// with the Bot API's sendMessage method:
//
//	POST https://api.telegram.org/bot<token>/sendMessage
//	{
//	  "chat_id": "-1001234567890",
//	  "message_thread_id": 42,                // left out when not set
//	  "text": "<b><a href=\"https://status.example.com/monitors/1\">API</a></b>\nAPI is down: status 500",
//	  "parse_mode": "HTML",
//	  "disable_notification": true,           // left out unless silent
//	  "link_preview_options": {"is_disabled": true}
//	}
//
// The text is the monitor's name in bold, linked to its page when the
// site's public URL is set, and the message on the next line; a test has
// only its text, linked to the site. Everything that comes from outside the
// code (names, reasons, URLs) is HTML-escaped, so a monitor named "<b>"
// shows as such and can't break the markup.
//
// An error answer is {"ok": false, "error_code": 401, "description":
// "Unauthorized"}; the send fails with the description. A 429 is Telegram's
// flood limit and says how long to wait in parameters.retry_after: Send
// waits it out when that is short and fits in the time it has, and fails
// with a notify.RetryAfterError otherwise, so the outbox waits at least
// that long.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "telegram"

// apiURL is the Bot API's address.
const apiURL = "https://api.telegram.org"

const (
	// timeout bounds one request, so a slow answer can't hold up others.
	timeout = 10 * time.Second
	// maxTries is how many requests one send makes when Telegram keeps
	// answering 429.
	maxTries = 3
	// maxWait is the longest flood limit Send waits out itself. A longer
	// one fails the send, and the outbox tries again later.
	maxWait = 5 * time.Second
)

// Limits on the parts of a message, in characters. Telegram takes at most
// 4096 characters of text after the markup is parsed; these leave room for
// the line break.
const (
	maxName = 256
	maxText = 3500
)

// Notifier sends messages with Telegram bots. It is safe for concurrent use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{userAgent: "Statusly/" + version, client: notify.HTTPClient(timeout)}
}

// Validate checks a Telegram config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted: the bot token.
func (n *Notifier) Secrets() []string { return []string{"bot_token"} }

// message is the JSON body of a sendMessage request.
type message struct {
	ChatID              string             `json:"chat_id"`
	MessageThreadID     int64              `json:"message_thread_id,omitempty"`
	Text                string             `json:"text"`
	ParseMode           string             `json:"parse_mode"`
	DisableNotification bool               `json:"disable_notification,omitempty"`
	LinkPreviewOptions  linkPreviewOptions `json:"link_preview_options"`
}

type linkPreviewOptions struct {
	IsDisabled bool `json:"is_disabled"`
}

// body builds the request body for a message.
func body(cfg Config, msg notify.Message) message {
	m := message{
		ChatID:              cfg.ChatID,
		ParseMode:           "HTML",
		DisableNotification: cfg.Silent,
		// A preview of the status page would push the alert itself out
		// of view.
		LinkPreviewOptions: linkPreviewOptions{IsDisabled: true},
	}
	if cfg.MessageThreadID != nil {
		m.MessageThreadID = *cfg.MessageThreadID
	}
	if msg.Monitor != nil {
		m.Text = heading(clip(msg.Monitor.Name, maxName), msg.URL) + "\n" + html.EscapeString(clip(msg.Text, maxText))
	} else {
		// A test has no monitor; its text is its heading, which links to
		// the site.
		m.Text = heading(clip(msg.Text, maxText), msg.URL)
	}
	return m
}

// heading is text in bold, linked to url unless that is "".
func heading(text, url string) string {
	text = html.EscapeString(text)
	if url != "" {
		text = `<a href="` + html.EscapeString(url) + `">` + text + "</a>"
	}
	return "<b>" + text + "</b>"
}

// clip shortens s to at most n characters.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// encode is json.Marshal without escaping <, > and &, so the markup reads
// as it is on the wire too.
func encode(m message) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Send sends the message.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	payload, err := encode(body(cfg, msg))
	if err != nil {
		return err
	}
	return notify.RateLimit{Tries: maxTries, MaxWait: maxWait}.Do(ctx, func() (time.Duration, error) {
		return n.post(ctx, cfg.BotToken, payload)
	})
}

// post makes one sendMessage request with the bot's token. A 429 returns
// how long Telegram asks to wait, with the error; anything else returns a
// wait of 0. No error repeats the token.
func (n *Notifier) post(ctx context.Context, token string, payload []byte) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/bot"+token+"/sendMessage", bytes.NewReader(payload))
	if err != nil {
		// The error would repeat the URL, and with it the token.
		return 0, errors.New("invalid bot token")
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Content-Type", "application/json")

	res, err := n.client.Do(req)
	if err != nil {
		return 0, errors.New(notify.RequestError(ctx, err, timeout))
	}
	defer res.Body.Close()
	body := notify.ReadAnswer(res)
	switch {
	case res.StatusCode >= 200 && res.StatusCode <= 299:
		return 0, nil
	case res.StatusCode == http.StatusTooManyRequests:
		wait := retryAfter(body)
		return wait, fmt.Errorf("status 429: rate limited by Telegram, retry after %s", wait)
	default:
		return 0, errors.New(notify.StatusError(res.StatusCode, reason(body, token)))
	}
}

// answer is the JSON of an error answer, such as {"ok": false,
// "error_code": 400, "description": "Bad Request: chat not found"}, or of
// a 429, which adds "parameters": {"retry_after": 35}.
type answer struct {
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter float64 `json:"retry_after"`
	} `json:"parameters"`
}

// reason is what an error answer says went wrong: its description, or the
// answer itself when it isn't Telegram's JSON (from a proxy, say), with
// the token cut out in case the answer repeats the request's path.
func reason(body []byte, token string) []byte {
	var a answer
	if json.Unmarshal(body, &a) == nil && a.Description != "" {
		body = []byte(a.Description)
	}
	return bytes.ReplaceAll(body, []byte(token), []byte("…"))
}

// retryAfter is how long a 429 asks to wait: parameters.retry_after, in
// seconds (see notify.RetryWait).
func retryAfter(body []byte) time.Duration {
	var a answer
	_ = json.Unmarshal(body, &a) // an answer that isn't JSON names no wait
	return notify.RetryWait(a.Parameters.RetryAfter)
}
