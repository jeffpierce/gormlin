package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnqueueDiscordFrames pins new frame projections to the exact current Main
// and remote destination. It never creates transcript frames or moves Main.
func (s *Store) EnqueueDiscordFrames(ctx context.Context, endpoint seam.SurfaceEndpoint, destination seam.DiscordDestination, limit int) ([]seam.DiscordDelivery, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	out := make([]seam.DiscordDelivery, 0, 1)
	if err := validateDiscordDestination(destination); err != nil {
		return out, err
	}
	// Projection is a read/compute/write sequence over the transcript and the
	// in-process cursor. Only one caller may mint a delivery for that sequence.
	discordProjectionCreationMu.Lock()
	defer discordProjectionCreationMu.Unlock()
	// An earlier outcome whose transcript line is still unsaved does not hold
	// this projection back: the outcome is already recorded in memory, and the
	// background writer saves the line (discord_delivery_reconcile.go).
	if limit < 1 || limit > 250 {
		limit = 100
	}
	// Any unfinished row for this exact remote binding blocks reprojection,
	// even when a pending rate-limit retry is not due yet. Only a due pending
	// retry is returned to the host; interrupted and failed rows need an
	// explicit reroute.
	if unresolved, due := readDiscordUnresolved(endpoint, destination); unresolved != nil {
		if due {
			return append(out, *unresolved), nil
		}
		return out, nil
	}
	if origin, err := s.enqueueDiscordOrigins(ctx, endpoint, destination, limit); err != nil || len(origin) > 0 {
		return origin, err
	}
	main, err := readStandingRoute(ctx)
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
		s.log.Warn("conversation.discord.result_unreadable", "effect", "the Discord answer is not delivered until the transcript is readable", "module", "conversation", "conversation_id", main.Target.ConversationID,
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
	delivery, err := createDiscordDelivery(endpoint, destination, main.Target.ConversationID, projected, cursorThrough)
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
	return s.recordDiscordDelivery(ctx, endpoint, observed)
}

func (s *Store) RerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	return s.rerouteDiscordDelivery(ctx, endpoint, deliveryID, destination, commandID)
}

func validDiscordDeliveryState(state string) bool {
	switch state {
	case "pending", "sending", "delivered", "failed", "interrupted":
		return true
	default:
		return false
	}
}

var _ seam.DiscordDeliverySink = (*Store)(nil)
