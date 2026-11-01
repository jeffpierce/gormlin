package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factDiscordRerouted is written before an explicit reroute takes effect. The
// embedded line is the NEW delivery (its destination identity, the sequence
// it continues from in ThroughSequence, the chunk nonces it goes out with and
// whether it is the finished reply); OldDeliveryID is the row it replaces.
// Never a message body.
const factDiscordRerouted = "discord_delivery_rerouted"

const rerouteCause = "explicit operator reroute"

type discordRerouteLine struct {
	discordDeliveredLine
	OldDeliveryID seam.OpaqueID `json:"old_delivery_id"`
	ChunkNonces   []string      `json:"chunk_nonces,omitempty"`
	Final         bool          `json:"final,omitempty"`
}

// appendDiscordRerouteLine makes a reroute durable. It is durable when it
// returns; the in-memory reroute happens only after it succeeds.
func appendDiscordRerouteLine(old seam.OpaqueID, next seam.DiscordDelivery, final bool) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record Discord reroute %s: %w", old, err)
	}
	line := discordRerouteLine{discordDeliveredLine: newDiscordDeliveredLine(next, nil), OldDeliveryID: old, Final: final}
	for _, c := range next.Chunks {
		line.ChunkNonces = append(line.ChunkNonces, c.Nonce)
	}
	if err := files.AppendFact(context.Background(), string(next.ConversationID), factDiscordRerouted, line); err != nil {
		return fmt.Errorf("conversation: record Discord reroute %s: %w", old, err)
	}
	slog.Info("discord reroute line appended", "module", "conversation", "receipt", true, "from_delivery_id", old,
		"delivery_id", next.DeliveryID, "conversation_id", next.ConversationID, "binding_revision", next.Destination.BindingRev)
	return nil
}

// restoreDiscordReroute marks the old row rerouted and rebuilds the new row
// pending to the new destination. A row the running process owns is left
// alone. It reports whether a new row was made.
func restoreDiscordReroute(conversation seam.OpaqueID, at time.Time, rl discordRerouteLine) bool {
	if rl.DeliveryID == "" || rl.OldDeliveryID == "" {
		return false
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	if old := st.deliveries[rl.OldDeliveryID]; old != nil && old.rebuilt && old.delivery.Status != "delivered" && old.delivery.Status != "rerouted" {
		old.delivery.Status, old.delivery.Cause, old.delivery.UpdatedAt = "rerouted", rerouteCause, at
	}
	if st.deliveries[rl.DeliveryID] != nil {
		return false
	}
	d := seam.DiscordDelivery{DeliveryID: rl.DeliveryID, EndpointID: rl.EndpointID, AttachmentID: rl.AttachmentID, ConversationID: conversation,
		FrameID: rl.FrameID, Sequence: rl.Sequence, OperationID: rl.OperationID,
		Destination: seam.DiscordDestination{IntegrationID: rl.IntegrationID, BotID: rl.BotID, OperatorID: rl.OperatorID, DMChannelID: rl.DMChannelID,
			BindingRev: rl.BindingRev, ConfigRev: rl.ConfigRev},
		ProjectionRev: rl.ProjectionRev, ThroughSequence: rl.ThroughSequence, Chunks: []seam.DiscordRenderChunk{}, RemoteMessageIDs: []string{},
		Status: "pending", Cause: rerouteCause, CreatedAt: at, UpdatedAt: at}
	st.deliveries[rl.DeliveryID] = &discordRecord{delivery: d, attempts: []seam.DiscordDeliveryAttemptReceipt{}, created: at, rebuilt: true,
		final: rl.Final, nonces: append([]string(nil), rl.ChunkNonces...)}
	return true
}
