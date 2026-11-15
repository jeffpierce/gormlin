package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factDiscordRerouted is written before an explicit reroute takes effect. The
// embedded line is the replacement delivery identity and covered sequence;
// CursorStartSequence is the prior delivered position. No message body is
// persisted here.
const factDiscordRerouted = "discord_delivery_rerouted"

const rerouteCause = "explicit operator reroute"

type discordRerouteLine struct {
	discordDeliveredLine
	OldDeliveryID seam.OpaqueID `json:"old_delivery_id"`
	CommandID     seam.OpaqueID `json:"command_id,omitempty"`
	ChunkNonces   []string      `json:"chunk_nonces,omitempty"`
	Final         bool          `json:"final,omitempty"`
}

// appendDiscordRerouteLine makes the transcript fact durable. If the append
// acknowledgement is uncertain, it confirms this exact line instead of
// creating another delivery identity.
func appendDiscordRerouteLine(old seam.OpaqueID, next seam.DiscordDelivery, commandID seam.OpaqueID, cursorStart int64, final bool) error {
	return appendDiscordRerouteLineContext(context.Background(), old, next, commandID, cursorStart, final)
}

func appendDiscordRerouteLineContext(ctx context.Context, old seam.OpaqueID, next seam.DiscordDelivery, commandID seam.OpaqueID, cursorStart int64, final bool) error {
	ctx = context.WithoutCancel(ctx)
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record Discord reroute %s: %w", old, err)
	}
	line := discordRerouteLine{discordDeliveredLine: newDiscordDeliveredLine(next, nil, cursorStart, true), OldDeliveryID: old, CommandID: commandID, Final: final}
	for _, c := range next.Chunks {
		line.ChunkNonces = append(line.ChunkNonces, c.Nonce)
	}
	if err := files.AppendFact(ctx, string(next.ConversationID), factDiscordRerouted, line); err != nil {
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, string(next.ConversationID), factDiscordRerouted, line, err, files); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, string(next.ConversationID))
			slog.Warn("discord reroute append reconciled", "module", "conversation", "receipt", true, "from_delivery_id", old,
				"delivery_id", next.DeliveryID, "command_id", commandID)
			return nil
		} else if reconcileErr != nil {
			return errors.Join(fmt.Errorf("conversation: record Discord reroute %s: %w", old, err), reconcileErr)
		}
		return fmt.Errorf("conversation: record Discord reroute %s: %w", old, err)
	}
	slog.Info("discord reroute line appended", "module", "conversation", "receipt", true, "from_delivery_id", old,
		"delivery_id", next.DeliveryID, "conversation_id", next.ConversationID, "binding_revision", next.Destination.BindingRev)
	return nil
}

// restoreDiscordReroute marks the old row replaced and rebuilds the new row
// pending to the new destination. The persisted start sequence reconstructs
// both cursors; delivery success alone advances either to ThroughSequence.
func restoreDiscordReroute(conversation seam.OpaqueID, at time.Time, rl discordRerouteLine) bool {
	if rl.DeliveryID == "" || rl.OldDeliveryID == "" {
		return false
	}
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	if old := st.deliveries[rl.OldDeliveryID]; old != nil && old.rebuilt && old.delivery.Status != "delivered" && old.delivery.Status != "rerouted" {
		old.delivery.Status, old.delivery.Cause, old.delivery.UpdatedAt = "rerouted", rerouteCause, at
	}
	if st.deliveries[rl.DeliveryID] != nil {
		return false
	}
	status, cause := "pending", rerouteCause
	if !rl.CursorStartKnown {
		status, cause = "interrupted", "A legacy Discord reroute has no preserved cursor start or covered sequence; it needs operator review before delivery."
	}
	d := seam.DiscordDelivery{DeliveryID: rl.DeliveryID, EndpointID: rl.EndpointID, AttachmentID: rl.AttachmentID, ConversationID: conversation,
		FrameID: rl.FrameID, Sequence: rl.Sequence, OperationID: rl.OperationID,
		Destination: seam.DiscordDestination{IntegrationID: rl.IntegrationID, BotID: rl.BotID, OperatorID: rl.OperatorID, DMChannelID: rl.DMChannelID,
			BindingRev: rl.BindingRev, ConfigRev: rl.ConfigRev},
		ProjectionRev: rl.ProjectionRev, ThroughSequence: rl.ThroughSequence, Chunks: []seam.DiscordRenderChunk{}, RemoteMessageIDs: []string{},
		Status: status, Cause: cause, CreatedAt: at, UpdatedAt: at}
	st.deliveries[rl.DeliveryID] = &discordRecord{delivery: d, attempts: []seam.DiscordDeliveryAttemptReceipt{}, created: at, rebuilt: true,
		final: rl.Final, nonces: append([]string(nil), rl.ChunkNonces...)}
	oldKey := discordCursorKey{rl.EndpointID, rl.IntegrationID, conversation, rl.BindingRev}
	newKey := discordCursorKey{rl.EndpointID, rl.IntegrationID, conversation, rl.BindingRev}
	if old := st.deliveries[rl.OldDeliveryID]; old != nil {
		oldKey = discordCursorKey{old.delivery.EndpointID, old.delivery.Destination.IntegrationID, conversation, old.delivery.Destination.BindingRev}
	}
	if !rl.CursorStartKnown {
		// Do not synthesize a boundary for an old reroute fact that discarded it.
		// The interrupted replacement still blocks accidental reprojection.
	} else if cursor := st.cursors[oldKey]; cursor == nil {
		st.cursors[oldKey] = &discordCursor{attachment: rl.AttachmentID, start: rl.CursorStartSequence, through: rl.CursorStartSequence, active: false}
	} else {
		cursor.active = false
	}
	newKey = discordCursorKey{rl.EndpointID, rl.IntegrationID, conversation, rl.BindingRev}
	if rl.CursorStartKnown {
		if cursor := st.cursors[newKey]; cursor == nil {
			st.cursors[newKey] = &discordCursor{attachment: rl.AttachmentID, start: rl.CursorStartSequence, through: rl.CursorStartSequence, active: true}
		} else {
			cursor.attachment, cursor.active = rl.AttachmentID, true
			if cursor.through > rl.CursorStartSequence {
				cursor.through = rl.CursorStartSequence
			}
			if cursor.start > rl.CursorStartSequence {
				cursor.start = rl.CursorStartSequence
			}
		}
	}
	projection := &discordProjection{OperationID: rl.OperationID, AttachmentID: rl.AttachmentID, ThroughSequence: rl.ThroughSequence,
		Revision: rl.ProjectionRev, RemoteIDs: []string{}, Finished: rl.Final,
		Frame: seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conversation, FrameID: rl.FrameID,
			ConversationSequence: rl.Sequence}, OperationID: rl.OperationID}}
	if rl.CursorStartKnown {
		st.projections[discordProjectionKey{rl.EndpointID, rl.IntegrationID, conversation, rl.OperationID, rl.BindingRev}] = projection
	}
	discordRerouteBook.to[rl.OldDeliveryID], discordRerouteBook.byOld[rl.DeliveryID] = rl.DeliveryID, rl.OldDeliveryID
	if rl.CursorStartKnown {
		discordRerouteBook.starts[rl.DeliveryID] = rl.CursorStartSequence
	}
	if rl.CommandID != "" {
		discordRerouteBook.commands[rl.CommandID] = rl.DeliveryID
	}
	return true
}
