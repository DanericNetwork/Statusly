// Package webpush sends notifications as web push messages to the browsers
// and installed apps of chosen users: the encryption of RFC 8291, the VAPID
// signature of RFC 8292 and the request of RFC 8030, on the standard library
// alone.
//
// A webpush channel names users; without any, it sends to every admin at
// send time. Each of their subscriptions (one per device that turned push
// on, kept by internal/push) gets the message. A push service that answers
// 404 or 410 has dropped the subscription, so it is deleted at once.
package webpush

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

// Type is the channel type's name.
const Type = "webpush"

const (
	// timeout bounds one push, so a slow push service can't hold up others.
	timeout = 10 * time.Second
	// ttl is how long a push service keeps a message for a device that is
	// offline. An alert a day old is still worth seeing.
	ttl = 24 * time.Hour
	// maxUsers bounds a channel's list of users.
	maxUsers = 100
	// maxBody bounds the notification's text, well inside maxPlaintext.
	maxBody = 1000
	// MaxEndpoint bounds a subscription's endpoint URL.
	MaxEndpoint = 2048
)

// Subscription is one device's push subscription.
type Subscription struct {
	ID       int64
	Endpoint string
	// P256dh and Auth are the browser's keys, base64url.
	P256dh string
	Auth   string
}

// Store finds the subscriptions to send to and forgets expired ones:
// *push.Service.
type Store interface {
	// Subscriptions returns the subscriptions of the active users with
	// ids, or of every active admin when ids is empty.
	Subscriptions(ctx context.Context, userIDs []int64) ([]Subscription, error)
	// Expire deletes a subscription its push service no longer knows.
	Expire(ctx context.Context, id int64) error
}

// Options are the notifier's settings, read for every send so a change
// applies at once.
type Options struct {
	// Version goes into the User-Agent.
	Version string
	// PrivateKey is the VAPID private key (settings.VAPIDPrivateKey).
	PrivateKey func() string
	// Subject is the contact push services may use, a mailto: or https:
	// URL, or "".
	Subject func() string
	// SiteName titles a notification that isn't about a monitor.
	SiteName func() string
	Logger   *slog.Logger
}

// Notifier sends alerts as web push messages. It is safe for concurrent use.
type Notifier struct {
	store     Store
	opts      Options
	userAgent string
	client    *http.Client
	now       func() time.Time
}

// New returns the notifier.
func New(store Store, opts Options) *Notifier {
	return &Notifier{
		store:     store,
		opts:      opts,
		userAgent: "Statusly/" + opts.Version,
		client:    notify.HTTPClient(timeout),
		now:       time.Now,
	}
}

// Config is a webpush channel's config: the users whose devices get the
// alerts. An empty list means every admin.
type Config struct {
	UserIDs []int64 `json:"user_ids"`
}

func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		// The form shows one list, so an error on one of its items, such
		// as "user_ids.0", goes on the list.
		if fields, ok := errors.AsType[check.FieldErrors](err); ok {
			for name, msg := range fields {
				if strings.HasPrefix(name, "user_ids.") {
					return c, check.FieldErrors{"user_ids": msg}
				}
			}
		}
		return c, err
	}
	if len(c.UserIDs) > maxUsers {
		return c, check.FieldErrors{"user_ids": fmt.Sprintf("Choose at most %d people.", maxUsers)}
	}
	for i, id := range c.UserIDs {
		if id <= 0 {
			return c, check.FieldErrors{"user_ids": "Use the ids of people."}
		}
		if slices.Contains(c.UserIDs[:i], id) {
			return c, check.FieldErrors{"user_ids": "A person is in the list twice."}
		}
	}
	return c, nil
}

// Validate checks a webpush config. A user that doesn't exist (any more) is
// skipped at send time, as one who turned push off is.
func (n *Notifier) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// CheckEndpoint returns what is wrong with a subscription's endpoint, or "".
// Push services are reached over https only.
func CheckEndpoint(endpoint string) string {
	if len(endpoint) > MaxEndpoint {
		return fmt.Sprintf("Use at most %d characters.", MaxEndpoint)
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "Use the https:// address of a push service."
	}
	return ""
}

// payload is what the service worker (apps/web/public/sw.js) gets.
type payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL is the page a click opens, a path on the site, so it works
	// without the public URL setting.
	URL string `json:"url"`
	// Tag groups notifications on the device: a new one about the same
	// monitor replaces the last.
	Tag string `json:"tag"`
}

// payloadFor turns a message into the notification.
func (n *Notifier) payloadFor(msg notify.Message) payload {
	p := payload{Title: n.opts.SiteName(), Body: msg.Text, URL: "/", Tag: string(msg.Event)}
	if msg.Monitor != nil {
		p.Title = msg.Monitor.Name
		p.URL = "/monitors/" + strconv.FormatInt(msg.Monitor.ID, 10)
		p.Tag = "monitor-" + strconv.FormatInt(msg.Monitor.ID, 10)
	}
	if msg.Maintenance != nil {
		p.URL = "/maintenance"
		p.Tag = "maintenance-" + strconv.FormatInt(msg.Maintenance.ID, 10)
	}
	if msg.Agent != nil {
		p.URL = "/admin/agents"
		p.Tag = "agent-" + strconv.FormatInt(msg.Agent.ID, 10)
	}
	if utf8.RuneCountInString(p.Body) > maxBody {
		p.Body = string([]rune(p.Body)[:maxBody-1]) + "…"
	}
	return p
}

// Send pushes the message to every subscription of the channel's users, at
// once. It succeeds when at least one device got it: trying again would
// notify those twice. The failures of the others are logged.
func (n *Notifier) Send(ctx context.Context, config json.RawMessage, msg notify.Message) error {
	cfg, err := parse(config)
	if err != nil {
		return err
	}
	key, err := parseKey(n.opts.PrivateKey())
	if err != nil {
		return err
	}
	subs, err := n.store.Subscriptions(ctx, cfg.UserIDs)
	if err != nil {
		return fmt.Errorf("find the devices: %w", err)
	}
	if len(subs) == 0 {
		return errors.New("nobody it sends to has turned on push on a device")
	}
	p := n.payloadFor(msg)
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	// Only a down alert is urgent enough to wake a device that saves power.
	urgency := "normal"
	if msg.Event == notify.MonitorDown {
		urgency = "high"
	}
	req := request{body: body, urgency: urgency, subject: n.opts.Subject()}
	if msg.Monitor != nil {
		// A message still waiting at the push service is replaced by a
		// newer one about the same monitor.
		req.topic = p.Tag
	}

	errs := make([]error, len(subs))
	var wg sync.WaitGroup
	for i, sub := range subs {
		wg.Go(func() { errs[i] = n.push(ctx, key, sub, req) })
	}
	wg.Wait()

	delivered, expired := 0, 0
	var failed []error
	for i, err := range errs {
		switch {
		case err == nil:
			delivered++
		case errors.Is(err, errExpired):
			expired++
		default:
			failed = append(failed, err)
			n.opts.Logger.WarnContext(ctx, "web push to a device failed", "subscription_id", subs[i].ID, "error", err)
		}
	}
	switch {
	case delivered > 0:
		return nil
	case len(failed) == 0:
		return fmt.Errorf("every device (%d) had turned push off; it was removed", expired)
	case len(failed) == 1:
		return failed[0]
	default:
		return fmt.Errorf("%d devices failed: %w", len(failed), failed[0])
	}
}

// errExpired means the push service no longer knows a subscription.
var errExpired = errors.New("the subscription has expired")

// request is what one push sends, the same for every device.
type request struct {
	body    []byte
	urgency string
	topic   string
	subject string
}

// push sends one message to one subscription. A subscription its push
// service has dropped is deleted, and the error is errExpired.
func (n *Notifier) push(ctx context.Context, key *ecdsa.PrivateKey, sub Subscription, r request) error {
	endpoint, err := url.Parse(sub.Endpoint)
	if err != nil || CheckEndpoint(sub.Endpoint) != "" {
		return errors.New("the device's endpoint is not an https URL")
	}
	body, err := encrypt(r.body, sub.P256dh, sub.Auth)
	if err != nil {
		return err
	}
	auth, err := authorization(key, endpoint, r.subject, n.now())
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", n.userAgent)
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", r.urgency)
	if r.topic != "" {
		req.Header.Set("Topic", r.topic)
	}

	res, err := n.client.Do(req)
	if err != nil {
		return errors.New(notify.RequestError(ctx, err, timeout))
	}
	defer res.Body.Close()
	answer := notify.ReadAnswer(res)
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		// The browser unsubscribed, or the subscription expired: it will
		// never work again. The context may be nearly used up, but the
		// delete must not be lost to it.
		if err := n.store.Expire(context.WithoutCancel(ctx), sub.ID); err != nil {
			return fmt.Errorf("remove an expired device: %w", err)
		}
		n.opts.Logger.InfoContext(ctx, "removed an expired web push subscription", "subscription_id", sub.ID)
		return errExpired
	default:
		return errors.New(notify.StatusError(res.StatusCode, answer))
	}
}
