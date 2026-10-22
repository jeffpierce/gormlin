package teams

import (
	"context"
	"database/sql"
	"fmt"
)

// ReadSequence is the durable read cursor for one principal and destination.
// A missing row means that principal has not acknowledged any sequence yet.
func (s *Store) ReadSequence(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, channelIDs ...string) (int64, error) {
	channelID := firstChannelID(channelIDs)
	if s == nil || s.ledger == nil {
		return 0, fmt.Errorf("teams: store unavailable")
	}
	if principalID == "" || validateCoordinates(channel, targetAgentID, channelID, 0, 0, 100) != nil {
		return 0, fmt.Errorf("teams: invalid read coordinate")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Close()
	var sequence int64
	err = tx.QueryRow(ctx, `SELECT last_sequence FROM teams_reads WHERE principal_id=? AND channel_kind=? AND target_agent_id=? AND channel_id=?`, principalID, channel, targetAgentID, channelID).Scan(&sequence)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return sequence, err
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
