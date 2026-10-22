package teams

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func validateCoordinates(channel ChannelKind, target, channelID string, before, after int64, limit int) error {
	if !channel.Valid() || before < 0 || after < 0 || (before != 0 && after != 0) || limit < 1 || limit > 100 {
		return fmt.Errorf("teams: invalid history coordinate")
	}
	switch channel {
	case ChannelBroadcast:
		if target != "" || channelID != "" {
			return ErrUnexpectedTarget
		}
	case ChannelAgent:
		if target == "" {
			return ErrMissingTarget
		}
		if channelID != "" {
			return ErrUnexpectedTarget
		}
	case ChannelTeam:
		if target != "" || channelID == "" {
			return ErrInvalidChannel
		}
	}
	return nil
}

func activityKind(state DeliveryState) string { return string(state) }

func insertActivityTx(ctx context.Context, tx *ledger.WriteTx, message Message, delivery *Delivery, kind string, observed time.Time) error {
	if observed.IsZero() {
		observed = time.Now().UTC()
	}
	activityID := "teams-activity-message-" + message.MessageID
	activityKey := "message:" + message.MessageID
	var deliveryID, recipient, operationID, receiptID string
	if delivery != nil {
		deliveryID, recipient, operationID, receiptID = delivery.DeliveryID, delivery.TargetAgentID, delivery.OperationID, delivery.ReceiptID
		activityID = "teams-activity-delivery-" + deliveryID + "-" + kind + "-" + operationID + "-" + receiptID
		activityKey = "delivery:" + deliveryID + ":" + kind + ":" + operationID + ":" + receiptID
	}
	state := message.State
	if delivery != nil {
		state = delivery.State
	}
	_, err := tx.Exec(ctx, `INSERT OR IGNORE INTO teams_activity(activity_id,activity_key,message_id,delivery_id,channel_kind,target_agent_id,channel_id,activity_kind,delivery_target_agent_id,operation_id,receipt_id,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		activityID, activityKey, message.MessageID, nullable(deliveryID), message.Channel, message.TargetAgentID, message.ChannelID, kind, nullable(recipient), nullable(operationID), nullable(receiptID), state, observed.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) activitySummaries(ctx context.Context, principalID string, destinations []Member) ([]ActivitySummary, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	named, err := listAllNamedChannelsTx(ctx, tx, principalID)
	if err != nil {
		return nil, err
	}
	return activitySummariesTx(ctx, tx, principalID, destinations, named)
}

func activitySummariesTx(ctx context.Context, tx *ledger.ReadTx, principalID string, destinations []Member, named []NamedChannel) ([]ActivitySummary, error) {
	out := make([]ActivitySummary, 0, len(destinations)+len(named)+1)
	appendOne := func(channel ChannelKind, target, channelID string) error {
		var row ActivitySummary
		row.Channel, row.TargetAgentID, row.ChannelID = channel, target, channelID
		err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT last_sequence FROM teams_reads WHERE principal_id=? AND channel_kind=? AND target_agent_id=? AND channel_id=?),0),COALESCE((SELECT activity_sequence FROM teams_reads WHERE principal_id=? AND channel_kind=? AND target_agent_id=? AND channel_id=?),0),COALESCE((SELECT MAX(activity_sequence) FROM teams_activity WHERE channel_kind=? AND target_agent_id=? AND channel_id=?),0),COALESCE((SELECT COUNT(DISTINCT m.message_id) FROM teams_activity a JOIN teams_messages m ON m.message_id=a.message_id WHERE a.channel_kind=? AND a.target_agent_id=? AND a.channel_id=? AND NOT (a.activity_sequence<=COALESCE((SELECT activity_sequence FROM teams_reads WHERE principal_id=? AND channel_kind=? AND target_agent_id=? AND channel_id=?),0) OR EXISTS (SELECT 1 FROM teams_activity_acks ack WHERE ack.principal_id=? AND ack.activity_sequence=a.activity_sequence)) AND (m.sender_id<>? OR a.activity_kind<>'admitted')),0)`, principalID, channel, target, channelID, principalID, channel, target, channelID, channel, target, channelID, channel, target, channelID, principalID, channel, target, channelID, principalID, principalID).Scan(&row.ReadSequence, &row.ReadActivitySequence, &row.LatestActivitySequence, &row.UnreadCount)
		if err != nil {
			return err
		}
		out = append(out, row)
		return nil
	}
	if err := appendOne(ChannelBroadcast, "", ""); err != nil {
		return nil, err
	}
	for _, member := range destinations {
		if member.StandingAgentID == "" {
			continue
		}
		if err := appendOne(ChannelAgent, member.StandingAgentID, ""); err != nil {
			return nil, err
		}
	}
	for _, channel := range named {
		if err := appendOne(ChannelTeam, "", channel.ChannelID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type MarkReadResult struct{ Sequence, ActivitySequence int64 }

func (s *Store) MarkReadBound(ctx context.Context, principalID string, channel ChannelKind, target string, sequence, activitySequence int64, channelIDs ...string) (MarkReadResult, error) {
	channelID := firstChannelID(channelIDs)
	if s == nil || s.ledger == nil || principalID == "" || validateCoordinates(channel, target, channelID, 0, 0, 100) != nil || sequence < 0 || activitySequence < 0 {
		return MarkReadResult{}, fmt.Errorf("teams: invalid read coordinate")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return MarkReadResult{}, err
	}
	defer tx.Rollback()
	if sequence > 0 {
		var exists int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM teams_messages WHERE sequence=? AND channel_kind=? AND COALESCE(target_agent_id,'')=? AND COALESCE(channel_id,'')=?`, sequence, channel, target, channelID).Scan(&exists); err != nil {
			return MarkReadResult{}, fmt.Errorf("teams: message read bound is not this destination")
		}
	}
	if activitySequence > 0 {
		var exists int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM teams_activity WHERE activity_sequence=? AND channel_kind=? AND target_agent_id=? AND channel_id=?`, activitySequence, channel, target, channelID).Scan(&exists); err != nil {
			return MarkReadResult{}, fmt.Errorf("teams: activity read bound is not this destination")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO teams_reads(principal_id,channel_kind,target_agent_id,channel_id,last_sequence,activity_sequence,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(principal_id,channel_kind,target_agent_id,channel_id) DO UPDATE SET last_sequence=MAX(teams_reads.last_sequence,excluded.last_sequence),activity_sequence=MAX(teams_reads.activity_sequence,excluded.activity_sequence),updated_at=CASE WHEN excluded.last_sequence>teams_reads.last_sequence OR excluded.activity_sequence>teams_reads.activity_sequence THEN excluded.updated_at ELSE teams_reads.updated_at END`, principalID, channel, target, channelID, sequence, activitySequence, now)
	if err != nil {
		return MarkReadResult{}, err
	}
	if sequence > 0 {
		if _, err := tx.Exec(ctx, `INSERT OR IGNORE INTO teams_activity_acks(principal_id,activity_sequence,acknowledged_at) SELECT ?,a.activity_sequence,? FROM teams_activity a JOIN teams_messages m ON m.message_id=a.message_id WHERE a.channel_kind=? AND a.target_agent_id=? AND a.channel_id=? AND a.activity_kind='admitted' AND m.sequence<=?`, principalID, now, channel, target, channelID, sequence); err != nil {
			return MarkReadResult{}, err
		}
	}
	var applied MarkReadResult
	if err := tx.QueryRow(ctx, `SELECT last_sequence,activity_sequence FROM teams_reads WHERE principal_id=? AND channel_kind=? AND target_agent_id=? AND channel_id=?`, principalID, channel, target, channelID).Scan(&applied.Sequence, &applied.ActivitySequence); err != nil {
		return MarkReadResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return MarkReadResult{}, err
	}
	return applied, nil
}
