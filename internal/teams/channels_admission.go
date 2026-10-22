package teams

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func validateNamedAdmission(
	ctx context.Context,
	tx *ledger.WriteTx,
	request MessageRequest,
	recipients []Recipient,
	revision int64,
	memberIDs []string,
) error {
	if request.SenderID == "" || request.ChannelID == "" || revision < 1 {
		return ErrChannelMissing
	}
	var principal, state string
	var currentRevision int64
	err := tx.QueryRow(ctx, `SELECT principal_id,state,revision FROM teams_channels WHERE channel_id=?`, request.ChannelID).
		Scan(&principal, &state, &currentRevision)
	if err != nil {
		if err == sql.ErrNoRows {
			return ErrChannelMissing
		}
		return err
	}
	if principal != request.SenderID {
		return ErrChannelMissing
	}
	if NamedChannelState(state) != NamedChannelActive {
		return ErrChannelArchived
	}
	if currentRevision != revision {
		return ErrStaleChannel
	}

	rows, err := tx.Query(ctx, `SELECT standing_agent_id FROM teams_channel_members WHERE principal_id=? AND channel_id=? ORDER BY standing_agent_id`, request.SenderID, request.ChannelID)
	if err != nil {
		return err
	}
	defer rows.Close()
	index := 0
	for rows.Next() {
		var memberID string
		if err := rows.Scan(&memberID); err != nil {
			return err
		}
		if index >= len(memberIDs) || index >= len(recipients) || memberIDs[index] != memberID || recipients[index].AgentID != memberID {
			return ErrStaleChannel
		}
		index++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if index != len(memberIDs) || index != len(recipients) {
		return ErrStaleChannel
	}
	return nil
}
