package conversation

import (
	"context"
	"fmt"
	"time"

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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	// Drain retained work for its pinned conversation and remote destination
	// before consulting Main. A tab switch or newer binding cannot redirect it.
	pending, err := readDiscordPendingTx(ctx, tx, endpoint, destination)
	if err != nil {
		return out, err
	}
	if pending != nil {
		out = append(out, *pending)
		return out, tx.Commit()
	}
	main, err := routeTx(ctx, tx)
	if err != nil {
		return out, err
	}
	attachment, cursorThrough, err := ensureDiscordCursorTx(ctx, tx, endpoint, destination, main.Target.ConversationID)
	if err != nil {
		return out, err
	}
	projection, exists, err := readDiscordProjectionTx(ctx, tx, endpoint, destination, main.Target.ConversationID, cursorThrough)
	if err != nil {
		return out, err
	}
	if !exists {
		projection.ThroughSequence = cursorThrough
	}
	frames, err := readDiscordFramesTx(ctx, tx, attachment, projection.ThroughSequence, limit)
	if err != nil {
		return out, err
	}
	// With transcript files the ledger's result frame carries no body; the
	// canonical answer comes from the file, exactly as a page reads it. A
	// backlog whose delta frames were compacted still delivers the whole
	// answer from here.
	if err = hydrateResultFramesFromReader(ctx, tx, s.transcriptFiles, frames); err != nil {
		s.log.Warn("conversation.discord.result_unreadable", "module", "conversation", "conversation_id", main.Target.ConversationID,
			"after_sequence", projection.ThroughSequence, "cause", err.Error())
		return out, fmt.Errorf("conversation: read the canonical answer for Discord delivery: %w", err)
	}
	if len(frames) == 0 {
		return out, tx.Commit()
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
		if err = saveDiscordProjectionTx(ctx, tx, endpoint, destination, main.Target.ConversationID, projected, exists); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, `UPDATE discord_delivery_cursors SET through_sequence=?,updated_at=? WHERE endpoint_id=? AND integration_id=?
			AND conversation_id=? AND binding_revision=? AND through_sequence<=?`, projected.ThroughSequence, time.Now().UTC().Format(time.RFC3339Nano),
			string(endpoint.EndpointID), string(destination.IntegrationID), string(main.Target.ConversationID), destination.BindingRev, projected.ThroughSequence); err != nil {
			return out, err
		}
		return out, tx.Commit()
	}
	delivery, err := createDiscordDeliveryTx(ctx, tx, endpoint, destination, main.Target.ConversationID, projected)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return append(out, delivery), nil
}

// RecordDiscordDelivery records a transport observation against its immutable
// destination. Only definitive delivery advances the Discord sink cursor.
func (s *Store) RecordDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, observed seam.DiscordDelivery) error {
	if observed.DeliveryID == "" || observed.AttemptID == "" || !validDiscordDeliveryState(observed.Status) {
		return admissionProtocol("discord_delivery_invalid", "The Discord delivery observation is incomplete.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if endpoint.EndpointID != observed.EndpointID {
		return admissionProtocol("discord_endpoint_mismatch", "The delivery observation belongs to a different host endpoint.")
	}
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return err
	}
	stored, err := readDiscordDeliveryTx(ctx, tx, observed.DeliveryID)
	if err != nil {
		return err
	}
	if !sameDiscordDelivery(stored, observed) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_changed", "The Discord delivery observation does not match its durable destination and render plan.")
	}
	return recordDiscordDeliveryTx(ctx, tx, stored, observed)
}

func (s *Store) RerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	return rerouteDiscordDelivery(ctx, s.ledger, endpoint, deliveryID, destination, commandID)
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
