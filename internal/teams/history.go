package teams

import (
	"context"
	"fmt"
)

func (s *Store) listHistoryLocked(channel ChannelKind, targetAgentID, channelID string, before, after, limit int64) (HistoryPage, error) {
	if err := validateCoordinates(channel, targetAgentID, channelID, before, after, int(limit)); err != nil {
		return HistoryPage{}, err
	}
	d, ok := s.dests[destKey{channel, targetAgentID, channelID}]
	if !ok {
		return HistoryPage{}, nil
	}
	descending := before == 0 && after == 0 || before != 0
	var out []Message
	if descending {
		for i := len(d.messages) - 1; i >= 0 && int64(len(out)) < limit; i-- {
			if before != 0 && d.messages[i].Sequence >= before {
				continue
			}
			out = append(out, *d.messages[i])
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	} else {
		for i := 0; i < len(d.messages) && int64(len(out)) < limit; i++ {
			if d.messages[i].Sequence > after {
				out = append(out, *d.messages[i])
			}
		}
	}
	page := HistoryPage{Messages: out}
	if len(out) == 0 {
		return page, nil
	}
	page.OldestSequence, page.NewestSequence = out[0].Sequence, out[len(out)-1].Sequence
	page.HasOlder, page.HasNewer = page.OldestSequence > 1, page.NewestSequence < int64(len(d.messages))
	return page, nil
}

func (s *Store) ListWithActivity(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, before, after, limit int64, members []Member) (HistoryPage, []ActivitySummary, error) {
	return s.ListDestinationWithActivity(ctx, principalID, channel, targetAgentID, "", before, after, limit, members)
}

func (s *Store) ListDestinationWithActivity(ctx context.Context, principalID string, channel ChannelKind, targetAgentID, channelID string, before, after, limit int64, members []Member) (HistoryPage, []ActivitySummary, error) {
	if s == nil || s.ledger == nil {
		return HistoryPage{}, nil, fmt.Errorf("teams: store unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return HistoryPage{}, nil, err
	}
	page, err := s.listHistoryLocked(channel, targetAgentID, channelID, before, after, limit)
	if err != nil {
		return HistoryPage{}, nil, err
	}
	named, err := s.allChannelsLocked(principalID)
	if err != nil {
		return HistoryPage{}, nil, err
	}
	return page, s.activitySummariesLocked(principalID, members, named), nil
}
