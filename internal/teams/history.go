package teams

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func listHistoryTx(ctx context.Context, tx *ledger.ReadTx, channel ChannelKind, targetAgentID, channelID string, before, after, limit int64) (HistoryPage, error) {
	if err := validateCoordinates(channel, targetAgentID, channelID, before, after, int(limit)); err != nil {
		return HistoryPage{}, err
	}
	query := `SELECT sequence,message_id,command_id,sender_id,channel_kind,COALESCE(target_agent_id,''),COALESCE(channel_id,''),channel_revision,body,state,created_at FROM teams_messages WHERE channel_kind=? AND COALESCE(target_agent_id,'')=? AND COALESCE(channel_id,'')=?`
	args := []any{channel, targetAgentID, channelID}
	descending := before == 0 && after == 0 || before != 0
	if before != 0 {
		query += ` AND sequence<?`
		args = append(args, before)
	}
	if after != 0 {
		query += ` AND sequence>?`
		args = append(args, after)
	}
	if descending {
		query += ` ORDER BY sequence DESC`
	} else {
		query += ` ORDER BY sequence ASC`
	}
	query += ` LIMIT ?`
	args = append(args, limit)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return HistoryPage{}, err
	}
	var out []Message
	for rows.Next() {
		message, scanErr := scanMessage(rows)
		if scanErr != nil {
			rows.Close()
			return HistoryPage{}, scanErr
		}
		out = append(out, message)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return HistoryPage{}, err
	}
	rows.Close()
	if descending {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	page := HistoryPage{Messages: out}
	if len(out) == 0 {
		return page, nil
	}
	page.OldestSequence, page.NewestSequence = out[0].Sequence, out[len(out)-1].Sequence
	var older, newer int
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teams_messages WHERE channel_kind=? AND COALESCE(target_agent_id,'')=? AND COALESCE(channel_id,'')=? AND sequence<?), EXISTS(SELECT 1 FROM teams_messages WHERE channel_kind=? AND COALESCE(target_agent_id,'')=? AND COALESCE(channel_id,'')=? AND sequence>?)`, channel, targetAgentID, channelID, page.OldestSequence, channel, targetAgentID, channelID, page.NewestSequence).Scan(&older, &newer); err != nil {
		return HistoryPage{}, err
	}
	page.HasOlder, page.HasNewer = older != 0, newer != 0
	return page, nil
}

func (s *Store) ListWithActivity(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, before, after, limit int64, members []Member) (HistoryPage, []ActivitySummary, error) {
	return s.ListDestinationWithActivity(ctx, principalID, channel, targetAgentID, "", before, after, limit, members)
}

func (s *Store) ListDestinationWithActivity(ctx context.Context, principalID string, channel ChannelKind, targetAgentID, channelID string, before, after, limit int64, members []Member) (HistoryPage, []ActivitySummary, error) {
	if s == nil || s.ledger == nil {
		return HistoryPage{}, nil, fmt.Errorf("teams: store unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return HistoryPage{}, nil, err
	}
	page, err := listHistoryTx(ctx, tx, channel, targetAgentID, channelID, before, after, limit)
	if err != nil {
		tx.Close()
		return HistoryPage{}, nil, err
	}
	named, err := listAllNamedChannelsTx(ctx, tx, principalID)
	if err != nil {
		tx.Close()
		return HistoryPage{}, nil, err
	}
	activity, err := activitySummariesTx(ctx, tx, principalID, members, named)
	tx.Close()
	if err != nil {
		return HistoryPage{}, nil, err
	}
	return page, activity, nil
}
