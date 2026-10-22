package conversation

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func prepareDiscordRerouteTx(ctx context.Context, tx *ledger.WriteTx, original seam.DiscordDelivery,
	destination seam.DiscordDestination) error {
	var through int64
	err := tx.QueryRow(ctx, `SELECT through_sequence FROM discord_delivery_cursors WHERE endpoint_id=? AND integration_id=?
		AND conversation_id=? AND binding_revision=?`, string(original.EndpointID), string(original.Destination.IntegrationID),
		string(original.ConversationID), original.Destination.BindingRev).Scan(&through)
	if err != nil {
		return admissionProtocol("discord_reroute_cursor_missing", "The original Discord delivery cursor is unavailable, so the output cannot be safely rerouted.")
	}
	var existing int64
	err = tx.QueryRow(ctx, `SELECT through_sequence FROM discord_delivery_cursors WHERE endpoint_id=? AND integration_id=?
		AND conversation_id=? AND binding_revision=?`, string(original.EndpointID), string(destination.IntegrationID),
		string(original.ConversationID), destination.BindingRev).Scan(&existing)
	if err == nil && existing > through {
		return admissionProtocol("discord_reroute_cursor_ahead", "The replacement Discord destination already has newer conversation output, so this earlier message cannot be inserted in order.")
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE discord_frame_deliveries SET status='rerouted',cause='explicit operator reroute',updated_at=? WHERE delivery_id=?`,
		time.Now().UTC().Format(time.RFC3339Nano), string(original.DeliveryID)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE discord_delivery_cursors SET active=0,updated_at=? WHERE endpoint_id=? AND integration_id=? AND active=1`,
		time.Now().UTC().Format(time.RFC3339Nano), string(original.EndpointID), string(destination.IntegrationID)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_delivery_cursors(endpoint_id,integration_id,conversation_id,attachment_id,bot_id,operator_id,dm_channel_id,
		binding_revision,config_revision,start_sequence,through_sequence,active,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,1,?)
		ON CONFLICT(endpoint_id,integration_id,conversation_id,binding_revision) DO UPDATE SET attachment_id=excluded.attachment_id,
		bot_id=excluded.bot_id,operator_id=excluded.operator_id,dm_channel_id=excluded.dm_channel_id,config_revision=excluded.config_revision,
		start_sequence=MIN(discord_delivery_cursors.start_sequence,excluded.start_sequence),
		through_sequence=MIN(discord_delivery_cursors.through_sequence,excluded.through_sequence),active=1,updated_at=excluded.updated_at`,
		string(original.EndpointID), string(destination.IntegrationID), string(original.ConversationID), string(original.AttachmentID),
		destination.BotID, destination.OperatorID, destination.DMChannelID, destination.BindingRev, destination.ConfigRev, through, through,
		time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
