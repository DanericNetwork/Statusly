package notification

import (
	"context"
	"fmt"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// AgentChannels returns the enabled channels among channelIDs with their
// secrets in the clear, for an agent that may send alerts itself, each
// with which of monitorIDs (the agent's monitors) link to it. A channel
// whose stored secret doesn't decrypt (another APP_SECRET_KEY) is left out
// with a warning, rather than sent without its secret.
func (s *Service) AgentChannels(ctx context.Context, channelIDs, monitorIDs []int64) ([]agentapi.Channel, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	rows, err := s.q.ListEnabledChannelsByID(ctx, channelIDs)
	if err != nil {
		return nil, fmt.Errorf("read channels: %w", err)
	}
	if monitorIDs == nil {
		monitorIDs = []int64{}
	}
	links, err := s.q.ListChannelMonitorLinks(ctx, store.ListChannelMonitorLinksParams{ChannelIds: channelIDs, MonitorIds: monitorIDs})
	if err != nil {
		return nil, fmt.Errorf("read channel links: %w", err)
	}
	linked := map[int64][]int64{}
	for _, l := range links {
		linked[l.ChannelID] = append(linked[l.ChannelID], l.MonitorID)
	}
	out := make([]agentapi.Channel, 0, len(rows))
	for _, row := range rows {
		config, err := s.open(row.Type, row.Config)
		if err != nil {
			s.log.WarnContext(ctx, "left a channel out of an agent's local alerts", "channel_id", row.ID, "error", err)
			continue
		}
		ids := linked[row.ID]
		if ids == nil {
			ids = []int64{}
		}
		out = append(out, agentapi.Channel{ID: row.ID, Name: row.Name, Type: row.Type, Config: config, MonitorIDs: ids})
	}
	return out, nil
}
