// Package webhook sends notifications as an HTTP POST with a JSON body to
// a URL of the user's choice:
//
//	{
//	  "event": "monitor_down",            // or "monitor_up", "test"
//	  "monitor": {"id": 1, "name": "API"}, // null for a test
//	  "status": "down",                    // "down" or "up"; left out without a monitor
//	  "message": "API is down: status 500",
//	  "reason": "status 500",              // left out when empty
//	  "downtime_seconds": 120,             // left out when 0
//	  "time": "2026-01-02T03:04:05Z",      // RFC 3339, UTC
//	  "url": "https://status.example.com/monitors/1" // left out when unknown
//	}
//
// With a secret set, the request carries
// "X-Statusly-Signature: sha256=<hex>", the lowercase hex HMAC-SHA256 of
// the raw body keyed with the secret. A receiver verifies it by computing
// the same HMAC over the body bytes exactly as received, before parsing,
// and comparing in constant time.
//
// Redirects are not followed: the configured URL must answer with a 2xx
// itself, so the body and signature never go somewhere else.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "webhook"

// SignatureHeader carries the body's signature when a secret is set.
const SignatureHeader = "X-Statusly-Signature"

const (
	// timeout bounds one send, so a slow receiver can't hold up others.
	timeout = 10 * time.Second
	// maxResponse is how much of the answer is read; only a snippet of
	// it ends up in an error.
	maxResponse = 4 << 10
	maxSnippet  = 100
)

// Notifier sends webhooks. It is safe for concurrent use.
type Notifier struct {
	userAgent string
	client    *http.Client
}

// New returns the notifier. version goes into the User-Agent.
func New(version string) *Notifier {
	return &Notifier{
		userAgent: "Statusly/" + version,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{}).DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          10,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   timeout,
				ResponseHeaderTimeout: timeout,
			},
			// A redirect is the answer, and fails: following it would send
			// the signed body to a URL nobody configured.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Validate checks a webhook config.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Secrets names the settings stored encrypted.
func (n *Notifier) Secrets() []string { return []string{"secret"} }

// payload is the JSON body.
type payload struct {
	Event           notify.Kind     `json:"event"`
	Monitor         *notify.Monitor `json:"monitor"`
	Status          string          `json:"status,omitempty"`
	Message         string          `json:"message"`
	Reason          string          `json:"reason,omitempty"`
	DowntimeSeconds int64           `json:"downtime_seconds,omitempty"`
	Time            string          `json:"time"`
	URL             string          `json:"url,omitempty"`
}

// Send posts the message.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload{
		Event:           msg.Event,
		Monitor:         msg.Monitor,
		Status:          msg.Status,
		Message:         msg.Text,
		Reason:          msg.Reason,
		DowntimeSeconds: int64(msg.Downtime / time.Second),
		Time:            msg.Time.UTC().Format(time.RFC3339),
		URL:             msg.URL,
	})
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", n.userAgent)
	for name, value := range cfg.Headers {
		req.Header.Set(name, value)
	}
	// Set after the configured headers, which must not change them.
	req.Header.Set("Content-Type", "application/json")
	if cfg.Secret != "" {
		req.Header.Set(SignatureHeader, Sign(cfg.Secret, body))
	} else {
		req.Header.Del(SignatureHeader)
	}

	res, err := n.client.Do(req)
	if err != nil {
		return errors.New(describe(ctx, err))
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return errors.New(statusError(res.StatusCode, answer))
	}
	return nil
}

// Sign returns the signature header's value for a body.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// statusError names a failed answer, with the start of its body when it
// is text, since receivers often say there what they didn't like.
func statusError(code int, body []byte) string {
	msg := "status " + strconv.Itoa(code)
	snippet := strings.Join(strings.Fields(string(body)), " ")
	if snippet == "" || !utf8.ValidString(snippet) {
		return msg
	}
	if utf8.RuneCountInString(snippet) > maxSnippet {
		snippet = string([]rune(snippet)[:maxSnippet-1]) + "…"
	}
	return fmt.Sprintf("%s: %s", msg, snippet)
}

// describe turns a request error into one short line.
func describe(ctx context.Context, err error) string {
	if reason := check.TimeoutReason(ctx, err, timeout); reason != "" {
		return reason
	}
	if reason := check.NetReason(err); reason != "" {
		return reason
	}
	// A *url.Error repeats the method and URL; the reason is enough.
	if inner := errors.Unwrap(err); inner != nil {
		err = inner
	}
	return err.Error()
}
