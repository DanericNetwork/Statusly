package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/notify/email"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
)

// Local alerts: an admin may let an agent send alerts itself while it
// can't reach the master, through channels the admin picks. The agent's
// config then carries those channels with their secrets in the clear, and
// the settings their types need (the SMTP server for email, the VAPID key
// for web push), so it copies secrets to the agent's server. It is off by
// default, and the secrets only go out over TLS.

// WindowSource gives an agent the maintenance windows that cover its
// monitors: *maintenance.Service.
type WindowSource interface {
	AgentWindows(ctx context.Context, monitorIDs []int64) ([]agentapi.MaintenanceWindow, error)
}

// ChannelSource opens an agent's local alert channels: *notification.Service.
type ChannelSource interface {
	AgentChannels(ctx context.Context, channelIDs, monitorIDs []int64) ([]agentapi.Channel, error)
}

// LocalAlertSources is where the parts of an agent's local alerts come
// from. Each is read for every config, so a change applies at once. A nil
// Channels turns local alerts off.
type LocalAlertSources struct {
	Channels ChannelSource
	Site     func() agentapi.Site
	SMTP     func() agentapi.SMTP
	WebPush  func() agentapi.WebPush
	// PushSubscriptions returns the devices of the active users with ids,
	// or of every active admin when ids is empty: *push.Service.
	PushSubscriptions func(ctx context.Context, userIDs []int64) ([]webpush.Subscription, error)
}

// withheldInsecure is local_alerts_withheld for a config asked for over
// plain http.
const withheldInsecure = "Local alerts are on, but this agent calls the master over plain http, " +
	"so the channels' secrets are not sent. Enroll the agent again with an https master URL."

// localAlerts returns what an agent with local alerts needs, or nil when
// they are off or none of its channels is enabled. overTLS says the config
// travels over TLS; without it the secrets are withheld, with the reason.
func (s *Service) localAlerts(ctx context.Context, agentID int64, monitorIDs []int64, overTLS bool) (*agentapi.LocalAlerts, string, error) {
	row, err := s.q.GetAgent(ctx, agentID)
	if err != nil {
		return nil, "", notFound(err)
	}
	if !row.AllowLocalAlerts || len(row.LocalAlertChannelIds) == 0 || s.local.Channels == nil {
		return nil, "", nil
	}
	if !overTLS {
		return nil, withheldInsecure, nil
	}
	channels, err := s.local.Channels.AgentChannels(ctx, row.LocalAlertChannelIds, monitorIDs)
	if err != nil {
		return nil, "", err
	}
	if len(channels) == 0 {
		return nil, "", nil
	}
	out := &agentapi.LocalAlerts{Agent: agentapi.Agent{ID: row.ID, Name: row.Name}, Site: s.local.Site(), Channels: channels}
	for i := range out.Channels {
		c := &out.Channels[i]
		switch c.Type {
		case email.Type:
			if out.SMTP == nil {
				smtp := s.local.SMTP()
				out.SMTP = &smtp
			}
		case webpush.Type:
			if out.WebPush == nil {
				keys := s.local.WebPush()
				out.WebPush = &keys
			}
			if c.Subscriptions, err = s.pushSubscriptions(ctx, c.Config); err != nil {
				return nil, "", fmt.Errorf("channel %d: %w", c.ID, err)
			}
		}
	}
	return out, "", nil
}

// pushSubscriptions returns the devices a webpush channel sends to now.
func (s *Service) pushSubscriptions(ctx context.Context, config json.RawMessage) ([]agentapi.PushSubscription, error) {
	var cfg webpush.Config
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("read the webpush config: %w", err)
	}
	if cfg.UserIDs == nil {
		cfg.UserIDs = []int64{}
	}
	subs, err := s.local.PushSubscriptions(ctx, cfg.UserIDs)
	if err != nil {
		return nil, fmt.Errorf("read push subscriptions: %w", err)
	}
	out := make([]agentapi.PushSubscription, len(subs))
	for i, sub := range subs {
		out[i] = agentapi.PushSubscription{ID: sub.ID, Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}
	}
	return out, nil
}

// secure reports whether an agent's call came over TLS: to this server
// directly, or to Caddy in front of it, which says so in
// X-Forwarded-Proto (and overwrites what a client sends, except from a
// trusted proxy such as a Cloudflare tunnel). A call to localhost counts
// too, since it never crosses a network.
func secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if protos := r.Header.Values("X-Forwarded-Proto"); len(protos) > 0 {
		last := protos[len(protos)-1]
		if i := strings.LastIndexByte(last, ','); i >= 0 {
			last = last[i+1:]
		}
		if strings.EqualFold(strings.TrimSpace(last), "https") {
			return true
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}
