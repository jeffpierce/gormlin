package conversation

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecoverDiscordDeliveries rebuilds routing from the Discord journals, marks any
// in-flight REST request interrupted, and rehydrates only known pending work.
// A sending row has an ambiguous external outcome and is never automatically
// sent again after restart.
func (s *Store) RecoverDiscordDeliveries(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if _, _, _, err = files.RebuildDiscordRoutes(); err != nil {
		return err
	}
	st := discordState
	st.mu.Lock()
	type candidate struct {
		id     seam.OpaqueID
		status string
	}
	var rows []candidate
	for id, rec := range st.deliveries {
		if rec.rebuilt && (rec.delivery.Status == "sending" || rec.delivery.Status == "pending") {
			rows = append(rows, candidate{id: id, status: rec.delivery.Status})
		}
	}
	st.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row.status == "sending" {
			if err := s.recoverSendingDelivery(ctx, row.id); err != nil {
				return err
			}
			continue
		}
		if err := s.recoverPendingDelivery(ctx, files, endpoint, row.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) recoverSendingDelivery(ctx context.Context, id seam.OpaqueID) error {
	st := discordState
	st.mu.Lock()
	rec := st.deliveries[id]
	if rec == nil || rec.delivery.Status != "sending" {
		st.mu.Unlock()
		return nil
	}
	delivery, final, nonces := rec.delivery, rec.final, append([]string(nil), rec.nonces...)
	st.mu.Unlock()
	cause := "Gormlin stopped during the Discord request; its remote result is unknown and it was not sent again."
	start, startKnown := discordDeliveryCursorStart(id)
	if err := appendDiscordAttemptLineContext(ctx, delivery, delivery.AttemptID, "interrupted", cause, delivery.RemoteMessageIDs,
		time.Time{}, start, startKnown, final, nonces); err != nil {
		s.log.Error("conversation.discord.delivery_interrupted_unwritten", "module", "conversation", "delivery_id", id,
			"cause", err.Error(), "remote_message_count", len(delivery.RemoteMessageIDs))
		return err
	}
	now := time.Now().UTC()
	st.mu.Lock()
	if current := st.deliveries[id]; current != nil && current.delivery.Status == "sending" && current.delivery.AttemptID == delivery.AttemptID {
		for i := range current.attempts {
			if current.attempts[i].AttemptID == delivery.AttemptID && current.attempts[i].Status == "sending" {
				current.attempts[i].Status, current.attempts[i].Cause, current.attempts[i].FinishedAt = "interrupted", cause, now
				current.attempts[i].RemoteMessageIDs = append([]string{}, delivery.RemoteMessageIDs...)
			}
		}
		current.delivery.Status, current.delivery.Cause, current.delivery.UpdatedAt = "interrupted", cause, now
		current.delivery.RemoteMessageIDs = append([]string{}, delivery.RemoteMessageIDs...)
		current.delivery.NextAttemptAt = time.Time{}
	}
	st.mu.Unlock()
	s.log.Info("conversation.discord.delivery_interrupted", "module", "conversation", "delivery_id", id,
		"remote_message_count", len(delivery.RemoteMessageIDs), "cause", cause)
	return nil
}

func (s *Store) recoverPendingDelivery(ctx context.Context, files *TranscriptFiles, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) error {
	st := discordState
	st.mu.Lock()
	rec := st.deliveries[id]
	if rec == nil || rec.delivery.Status != "pending" || !rec.rebuilt {
		st.mu.Unlock()
		return nil
	}
	delivery, final, nonces := rec.delivery, rec.final, append([]string(nil), rec.nonces...)
	st.mu.Unlock()
	if !final {
		return s.failUnrenderablePending(ctx, delivery, "the partial reply was only retained in process memory and cannot be rebuilt after restart")
	}
	start, found := discordDeliveryCursorStart(id)
	if !found {
		return s.failUnrenderablePending(ctx, delivery, "the saved cursor start is unavailable")
	}
	projection, chunks, err := renderDiscordDeliveryFromTranscript(ctx, delivery, start, nonces, final)
	if err != nil {
		return s.failUnrenderablePending(ctx, delivery, err.Error())
	}
	projection.Revision, projection.RemoteIDs = delivery.ProjectionRev, append([]string{}, delivery.RemoteMessageIDs...)
	projection.AttachmentID, projection.Finished = delivery.AttachmentID, final
	now := time.Now().UTC()
	st.mu.Lock()
	if current := st.deliveries[id]; current != nil && current.delivery.Status == "pending" {
		current.delivery.Chunks, current.delivery.UpdatedAt = chunks, now
		current.rebuilt, current.nonces, current.final = false, deliveryNonces(chunks), final
		key := discordProjectionKey{delivery.EndpointID, delivery.Destination.IntegrationID, delivery.ConversationID,
			delivery.OperationID, delivery.Destination.BindingRev}
		copyProjection := projection
		st.projections[key] = &copyProjection
	}
	st.mu.Unlock()
	s.log.Info("conversation.discord.pending_projection_restored", "module", "conversation", "delivery_id", id,
		"conversation_id", delivery.ConversationID, "through_sequence", delivery.ThroughSequence, "chunk_count", len(chunks),
		"next_attempt_at", delivery.NextAttemptAt)
	return nil
}

func (s *Store) failUnrenderablePending(ctx context.Context, delivery seam.DiscordDelivery, reason string) error {
	cause := "Prepared Discord delivery could not be reconstructed after restart; no new Discord request was made: " + reason
	start, startKnown := discordDeliveryCursorStart(delivery.DeliveryID)
	if err := appendDiscordAttemptLineContext(ctx, delivery, "", "failed", cause, delivery.RemoteMessageIDs, time.Time{}, start, startKnown, false, nil); err != nil {
		return err
	}
	st := discordState
	st.mu.Lock()
	if rec := st.deliveries[delivery.DeliveryID]; rec != nil && rec.delivery.Status == "pending" {
		rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = "failed", cause, time.Now().UTC()
		rec.delivery.NextAttemptAt = time.Time{}
	}
	st.mu.Unlock()
	return nil
}

// renderCommittedChunks remains the narrow final-result helper for callers
// that already have a durable result reference. It preserves the original
// nonces and verifies that the reply still has the same message count.
func renderCommittedChunks(ctx context.Context, files *TranscriptFiles, d seam.DiscordDelivery, nonces []string) ([]seam.DiscordRenderChunk, error) {
	if files == nil {
		return nil, fmt.Errorf("conversation: transcript files are unavailable")
	}
	start, found := discordDeliveryCursorStart(d.DeliveryID)
	if !found {
		return nil, fmt.Errorf("conversation: Discord cursor start is unavailable")
	}
	_, chunks, err := renderDiscordDeliveryFromTranscript(ctx, d, start, nonces, true)
	return chunks, err
}
