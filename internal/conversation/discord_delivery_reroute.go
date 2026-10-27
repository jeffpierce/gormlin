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
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.deliveries[deliveryID]
	if rec == nil {
		return out, conversationMissing("discord_delivery_missing")
	}
	original := rec.delivery
	if original.EndpointID != endpoint.EndpointID || original.Destination.IntegrationID != destination.IntegrationID || destination.BindingRev <= original.Destination.BindingRev {
		return out, admissionProtocol("discord_reroute_scope", "A Discord reroute must retain this integration and name a newer explicit destination binding.")
	}
	if original.Status != "pending" && original.Status != "failed" && original.Status != "uncertain" {
		return out, admissionProtocol("discord_reroute_state", "Only pending, failed, or uncertain Discord output can be explicitly rerouted.")
	}
	oldKey := discordCursorKey{original.EndpointID, original.Destination.IntegrationID, original.ConversationID, original.Destination.BindingRev}
	oldCursor := st.cursors[oldKey]
	if oldCursor == nil {
		return out, admissionProtocol("discord_reroute_cursor_missing", "The original Discord delivery cursor is unavailable, so the output cannot be safely rerouted.")
	}
	newKey := discordCursorKey{original.EndpointID, destination.IntegrationID, original.ConversationID, destination.BindingRev}
	if existing := st.cursors[newKey]; existing != nil && existing.through > oldCursor.through {
		return out, admissionProtocol("discord_reroute_cursor_ahead", "The replacement Discord destination already has newer conversation output, so this earlier message cannot be inserted in order.")
	}
	now := time.Now().UTC()
	rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = "rerouted", "explicit operator reroute", now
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
	out = original
	out.DeliveryID = seam.NewOpaqueID()
	out.Destination = destination
	out.Status = "pending"
	out.AttemptID, out.AttemptedAt, out.Cause = "", time.Time{}, ""
	out.RemoteMessageIDs = []string{}
	out.Chunks = append([]seam.DiscordRenderChunk(nil), original.Chunks...)
	for i := range out.Chunks {
		out.Chunks[i].Nonce = discordNonce(out.DeliveryID, i)
	}
	out.CreatedAt, out.UpdatedAt = now, now
	st.deliveries[out.DeliveryID] = &discordRecord{delivery: out, created: now}
	s.log.Info("conversation.discord.delivery_rerouted", "module", "conversation", "from_delivery_id", deliveryID, "delivery_id", out.DeliveryID,
		"command_id", commandID, "binding_revision", destination.BindingRev)
	return out, nil
}
