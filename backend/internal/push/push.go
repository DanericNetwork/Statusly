// Package push owns web push: the VAPID key and the subscriptions, one per
// device on which a user turned push notifications on. It serves the
// /api/push/vapid-key and /api/push/subscriptions routes, and gives the
// webpush channel type (internal/notify/webpush) the subscriptions to send
// to. Push monitors are another thing: their /api/push/{token} route lives
// in internal/monitor.
//
// Each user sees and removes only their own devices; a channel may send to
// any user's.
package push

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Service serves the push routes and keeps the subscriptions.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	cfg  *settings.Store
	log  *slog.Logger
	now  func() time.Time
}

// New returns a Service backed by pool, with the VAPID key in cfg.
func New(pool *pgxpool.Pool, cfg *settings.Store, logger *slog.Logger) *Service {
	return &Service{pool: pool, q: store.New(pool), cfg: cfg, log: logger, now: time.Now}
}

// EnsureKey generates the VAPID key on first start and stores it as a
// secret setting. A key from VAPID_PRIVATE_KEY, or one stored before, is
// kept: every subscription is bound to it.
//
// Two backends that start together on an empty database may both generate
// one; the last write wins, and settings.Watch brings both to it within
// moments, before anyone can have subscribed with the other.
func (s *Service) EnsureKey(ctx context.Context) error {
	if s.PrivateKey() != "" {
		return nil
	}
	key, err := webpush.GenerateKey()
	if err != nil {
		return fmt.Errorf("generate the VAPID key: %w", err)
	}
	value, err := json.Marshal(key)
	if err != nil {
		return err
	}
	if err := s.cfg.Set(ctx, settings.VAPIDPrivateKey.Name(), value); err != nil {
		return fmt.Errorf("store the VAPID key: %w", err)
	}
	s.log.InfoContext(ctx, "generated the VAPID key for web push")
	return nil
}

// PrivateKey is the VAPID private key, as the settings say now.
func (s *Service) PrivateKey() string {
	return settings.Get(s.cfg, settings.VAPIDPrivateKey)
}

// Subject is the contact push services get with every push: the public URL
// when it is https, else the From address of email, else nothing. Apple
// refuses pushes without one, but only reaches sites served over https.
func (s *Service) Subject() string {
	if u := settings.Get(s.cfg, settings.PublicURL); strings.HasPrefix(u, "https://") {
		return u
	}
	if from := settings.Get(s.cfg, settings.SMTPFrom); from != "" {
		return "mailto:" + from
	}
	return ""
}

// Subscriptions returns the subscriptions of the active users with ids, or
// of every active admin when ids is empty.
func (s *Service) Subscriptions(ctx context.Context, userIDs []int64) ([]webpush.Subscription, error) {
	if userIDs == nil {
		userIDs = []int64{}
	}
	rows, err := s.q.PushSubscriptionsForUsers(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	subs := make([]webpush.Subscription, len(rows))
	for i, row := range rows {
		subs[i] = webpush.Subscription{ID: row.ID, Endpoint: row.Endpoint, P256dh: row.P256dh, Auth: row.Auth}
	}
	return subs, nil
}

// Expire deletes a subscription its push service no longer knows.
func (s *Service) Expire(ctx context.Context, id int64) error {
	return s.q.DeletePushSubscription(ctx, id)
}
