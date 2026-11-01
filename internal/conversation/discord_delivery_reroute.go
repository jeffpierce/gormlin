package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rerouteDiscordDelivery moves unfinished output to a newer explicit
// destination, in order, without ever resending delivered output.
func (s *Store) rerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	var out seam.DiscordDelivery
	if commandID == "" || validateDiscordDestination(destination) != nil {
		return out, admissionProtocol("discord_reroute_invalid", "Rerouting Discord output requires a command identity and complete new destination.")
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.deliveries[deliveryID]
	if rec == nil {
		return out, conversationMissing("discord_delivery_missing")
	}
	original := rec.delivery
	if original.Status != "pending" && original.Status != "failed" && original.Status != "interrupted" {
		return out, admissionProtocol("discord_reroute_state", "Only pending, failed, or interrupted Discord output can be explicitly rerouted.")
	}
	oldKey := discordCursorKey{original.EndpointID, original.Destination.IntegrationID, original.ConversationID, original.Destination.BindingRev}
	oldCursor := st.cursors[oldKey]
	if oldCursor == nil && rec.resumed && rec.final {
		// A reply held at boot is a finished one, so the sequence its line
		// recorded is exactly where the replacement destination continues.
		oldCursor = &discordCursor{attachment: original.AttachmentID, start: original.ThroughSequence, through: original.ThroughSequence}
		s.log.Info("conversation.discord.reroute_cursor_from_transcript", "module", "conversation", "delivery_id", deliveryID,
			"conversation_id", original.ConversationID, "through_sequence", original.ThroughSequence, "binding_revision", original.Destination.BindingRev)
	}
	if oldCursor == nil {
		return out, admissionProtocol("discord_reroute_cursor_missing", "The original Discord delivery cursor is unavailable, so the output cannot be safely rerouted.")
	}
	newKey := discordCursorKey{original.EndpointID, destination.IntegrationID, original.ConversationID, destination.BindingRev}
	if existing := st.cursors[newKey]; existing != nil && existing.through > oldCursor.through {
		return out, admissionProtocol("discord_reroute_cursor_ahead", "The replacement Discord destination already has newer conversation output, so this earlier message cannot be inserted in order.")
	}
	now := time.Now().UTC()
	out = original
	out.DeliveryID = seam.NewOpaqueID()
	out.Destination = destination
	out.Status = "pending"
	out.AttemptID, out.AttemptedAt, out.Cause = "", time.Time{}, ""
	out.RemoteMessageIDs = []string{}
	out.Chunks = append([]seam.DiscordRenderChunk(nil), original.Chunks...)
	for i := range out.Chunks {
		out.Chunks[i].Nonce = discordChunkNonce(out.DeliveryID, i)
	}
	out.CreatedAt, out.UpdatedAt = now, now
	out.ThroughSequence = oldCursor.through
	// The reroute is durable before it takes effect; a failed write leaves the
	// old row exactly as it was.
	if err := appendDiscordRerouteLine(deliveryID, out, rec.final); err != nil {
		return seam.DiscordDelivery{}, err
	}
	rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = "rerouted", rerouteCause, now
	for k, c := range st.cursors {
		if k.endpoint == original.EndpointID && k.integration == destination.IntegrationID && c.active {
			c.active = false
		}
	}
	if existing := st.cursors[newKey]; existing != nil {
		existing.attachment, existing.active = original.AttachmentID, true
		if oldCursor.through < existing.through {
			existing.through = oldCursor.through
		}
		if oldCursor.through < existing.start {
			existing.start = oldCursor.through
		}
	} else {
		st.cursors[newKey] = &discordCursor{attachment: original.AttachmentID, start: oldCursor.through, through: oldCursor.through, active: true}
	}
	st.deliveries[out.DeliveryID] = &discordRecord{delivery: out, created: now, final: rec.final}
	s.log.Info("conversation.discord.delivery_rerouted", "module", "conversation", "from_delivery_id", deliveryID, "delivery_id", out.DeliveryID,
		"command_id", commandID, "binding_revision", destination.BindingRev)
	return out, nil
}
