package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnqueueDiscordFrames pins new frame projections to the exact current Main
// and remote destination. It never creates transcript frames or moves Main.
func (s *Store) EnqueueDiscordFrames(ctx context.Context, endpoint seam.SurfaceEndpoint, destination seam.DiscordDestination, limit int) ([]seam.DiscordDelivery, error) {
	out := make([]seam.DiscordDelivery, 0, 1)
	if err := validateDiscordDestination(destination); err != nil {
		return out, err
	}
	if limit < 1 || limit > 250 {
		limit = 100
	}
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	// Drain retained work for its pinned conversation and remote destination
	// before consulting Main. A tab switch or newer binding cannot redirect it.
	if pending := readDiscordPending(endpoint, destination); pending != nil {
		return append(out, *pending), nil
	}
	main, err := routeTx(ctx, nil)
	if err != nil {
		return out, err
	}
	attachment, cursorThrough, err := ensureDiscordCursor(ctx, endpoint, destination, main.Target.ConversationID)
	if err != nil {
		return out, err
	}
	projection, exists := readDiscordProjection(endpoint, destination, main.Target.ConversationID, cursorThrough)
	if !exists {
		projection.ThroughSequence = cursorThrough
	}
	frames, err := readDiscordFrames(ctx, main.Target.ConversationID, projection.ThroughSequence, limit)
	if err != nil {
		s.log.Warn("conversation.discord.result_unreadable", "module", "conversation", "conversation_id", main.Target.ConversationID,
			"after_sequence", projection.ThroughSequence, "cause", err.Error())
		return out, fmt.Errorf("conversation: read the canonical answer for Discord delivery: %w", err)
	}
	if len(frames) == 0 {
		return out, nil
	}
	if projection.OperationID == "" {
		projection.OperationID = frames[0].OperationID
	} else if frames[0].OperationID != projection.OperationID {
		projection = discordProjection{OperationID: frames[0].OperationID, ThroughSequence: cursorThrough,
			AttachmentID: attachment.AttachmentID}
	}
	projection.AttachmentID = attachment.AttachmentID
	projected := projectDiscordFrames(projection, frames)
	if projected.Content == projection.Content && !projected.Finished {
		saveDiscordProjection(endpoint, destination, main.Target.ConversationID, projected)
		st := discordState
		st.mu.Lock()
		if c := st.cursors[discordCursorKey{endpoint.EndpointID, destination.IntegrationID, main.Target.ConversationID, destination.BindingRev}]; c != nil && c.through <= projected.ThroughSequence {
			c.through = projected.ThroughSequence
		}
		st.mu.Unlock()
		return out, nil
	}
	delivery, err := createDiscordDelivery(endpoint, destination, main.Target.ConversationID, projected)
	if err != nil {
		return nil, err
	}
	s.log.Info("conversation.discord.delivery_queued", "module", "conversation", "delivery_id", delivery.DeliveryID,
		"conversation_id", delivery.ConversationID, "operation_id", delivery.OperationID, "chunk_count", len(delivery.Chunks), "through_sequence", delivery.ThroughSequence)
	return append(out, delivery), nil
}

// RecordDiscordDelivery records a transport observation against its immutable
// destination. Only definitive delivery advances the Discord sink cursor.
func (s *Store) RecordDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, observed seam.DiscordDelivery) error {
	if observed.DeliveryID == "" || observed.AttemptID == "" || !validDiscordDeliveryState(observed.Status) {
		return admissionProtocol("discord_delivery_invalid", "The Discord delivery observation is incomplete.")
	}
	if endpoint.EndpointID != observed.EndpointID {
		return admissionProtocol("discord_endpoint_mismatch", "The delivery observation belongs to a different host endpoint.")
	}
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return err
	}
	return s.recordDiscordDelivery(observed)
}

func (s *Store) RerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	return s.rerouteDiscordDelivery(ctx, endpoint, deliveryID, destination, commandID)
}

func validDiscordDeliveryState(state string) bool {
	switch state {
	case "pending", "sending", "delivered", "failed", "uncertain":
		return true
	default:
		return false
	}
}

var _ seam.DiscordDeliverySink = (*Store)(nil)
