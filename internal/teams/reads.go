package teams

import (
	"context"
	"fmt"
)

// ReadSequence is the read position for one principal and destination, taken
// from the destination transcript. No read line means nothing acknowledged.
func (s *Store) ReadSequence(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, channelIDs ...string) (int64, error) {
	channelID := firstChannelID(channelIDs)
	if s == nil || s.ledger == nil {
		return 0, fmt.Errorf("teams: store unavailable")
	}
	if principalID == "" || validateCoordinates(channel, targetAgentID, channelID, 0, 0, 100) != nil {
		return 0, fmt.Errorf("teams: invalid read coordinate")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return 0, err
	}
	if d, ok := s.dests[destKey{channel, targetAgentID, channelID}]; ok {
		return d.reads[principalID].seq, nil
	}
	return 0, nil
}

func (a *Authority) ReadSequence(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, channelIDs ...string) (int64, error) {
	if a == nil || a.store == nil {
		return 0, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.ReadSequence(ctx, principalID, channel, targetAgentID, channelIDs...)
}

func firstChannelID(ids []string) string {
	if len(ids) > 0 {
		return ids[0]
	}
	return ""
}
