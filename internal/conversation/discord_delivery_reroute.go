package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rerouteDiscordDelivery moves unfinished output to a newer explicit
// destination. The replacement covers the original sequence N, while both
// cursors begin at the prior delivered position M.
func (s *Store) rerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, deliveryID seam.OpaqueID,
	destination seam.DiscordDestination, commandID seam.OpaqueID) (seam.DiscordDelivery, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	var out seam.DiscordDelivery
	if commandID == "" || endpoint.EndpointID == "" || validateDiscordDestination(destination) != nil {
		return out, admissionProtocol("discord_reroute_invalid", "Rerouting Discord output requires a command identity and complete new destination.")
	}
	discordProjectionCreationMu.Lock()
	defer discordProjectionCreationMu.Unlock()
	// An earlier outcome whose transcript line is still unsaved does not hold a
	// reroute back: that outcome is already recorded in memory.

	for finished := map[seam.OpaqueID]bool{}; ; {
		completed, reserved, earlier, err := lookupDiscordRerouteReservation(commandID, deliveryID)
		if err != nil {
			return out, err
		} else if completed != "" {
			return discordDeliveryByID(completed)
		} else if reserved != nil {
			if err := reconcileDiscordRerouteFact(ctx, reserved); err != nil {
				s.warnRerouteLineUnsaved(reserved, err)
			}
			return s.applyDiscordReroute(commandID, reserved)
		}
		if earlier == nil || finished[earlier.commandID] {
			break
		}
		// An earlier reroute of this output is still saving its fact: it is
		// finished first, and this one applies to the delivery that now carries
		// the output.
		finished[earlier.commandID] = true
		if err := reconcileDiscordRerouteFact(ctx, earlier.reservation); err != nil {
			s.warnRerouteLineUnsaved(earlier.reservation, err)
		}
		if _, err := s.applyDiscordReroute(earlier.commandID, earlier.reservation); err != nil {
			return out, err
		}
		previous := deliveryID
		deliveryID = currentDiscordDelivery(deliveryID)
		s.log.Info("conversation.discord.reroute_queued", "module", "conversation", "command_id", commandID,
			"earlier_command_id", earlier.commandID, "delivery_id", previous, "current_delivery_id", deliveryID,
			"decision", "finish_earlier_then_apply", "cause", "earlier_reroute_fact_pending")
	}

	st := discordState
	st.mu.Lock()
	rec := st.deliveries[deliveryID]
	if rec == nil {
		st.mu.Unlock()
		return out, conversationMissing("discord_delivery_missing")
	}
	original, final, rebuilt := rec.delivery, rec.final, rec.rebuilt
	if original.Status != "pending" && original.Status != "failed" && original.Status != "interrupted" {
		st.mu.Unlock()
		return out, admissionProtocol("discord_reroute_state", "This Discord reply was already sent, or is being sent, so it is not sent again. Only unsent output can be rerouted.")
	}
	oldKey := discordCursorKey{original.EndpointID, original.Destination.IntegrationID, original.ConversationID, original.Destination.BindingRev}
	oldCursor := st.cursors[oldKey]
	cursorStart := int64(0)
	startKnown := false
	if oldCursor != nil {
		cursorStart = oldCursor.through
		startKnown = true
	}
	var priorProjection discordProjection
	var hasPriorProjection bool
	projectionKey := discordProjectionKey{original.EndpointID, original.Destination.IntegrationID, original.ConversationID,
		original.OperationID, original.Destination.BindingRev}
	if p := st.projections[projectionKey]; p != nil {
		priorProjection, hasPriorProjection = *p, true
	}
	st.mu.Unlock()
	if !startKnown {
		cursorStart, startKnown = discordDeliveryCursorStart(deliveryID)
	}
	if !startKnown {
		return out, admissionProtocol("discord_reroute_cursor_missing", "The original Discord delivery has no confirmed cursor position, so its covered sequence cannot be safely rerouted.")
	}
	if cursorStart > original.ThroughSequence {
		return out, admissionProtocol("discord_reroute_cursor_ahead", "The original Discord cursor is already beyond this delivery, so it cannot be rerouted in order.")
	}

	projection := priorProjection
	chunks := cloneDiscordChunks(original.Chunks)
	if !final && len(chunks) == 0 && hasPriorProjection && (priorProjection.Content != "" || len(priorProjection.Attachments) > 0) {
		chunks = renderDiscordChunks(priorProjection.Content, priorProjection.Attachments, false, original.DeliveryID)
	}
	if !final && len(chunks) == 0 && (rebuilt || !hasPriorProjection || (priorProjection.Content == "" && len(priorProjection.Attachments) == 0)) {
		return out, admissionProtocol("discord_reroute_partial_unavailable", "The interrupted partial Discord reply has no retained render after restart, so it cannot be safely rerouted.")
	}
	if !hasPriorProjection || len(chunks) == 0 {
		rebuilt, rebuiltChunks, err := renderDiscordDeliveryFromTranscript(ctx, original, cursorStart, nil, final)
		if err != nil {
			return out, fmt.Errorf("conversation: reconstruct the Discord reply before rerouting: %w", err)
		}
		if !hasPriorProjection {
			projection = rebuilt
		}
		if len(chunks) == 0 {
			chunks = rebuiltChunks
		}
	}
	newKey := discordCursorKey{original.EndpointID, destination.IntegrationID, original.ConversationID, destination.BindingRev}
	st.mu.Lock()
	if existing := st.cursors[newKey]; existing != nil && existing.through > cursorStart {
		st.mu.Unlock()
		return out, admissionProtocol("discord_reroute_cursor_ahead", "The replacement Discord destination already has newer conversation output, so this earlier message cannot be inserted in order.")
	}
	projection.Revision = nextDiscordProjectionRevision(st, newKey, original.ProjectionRev)
	st.mu.Unlock()

	now := time.Now().UTC()
	out = original
	out.DeliveryID, out.Destination = seam.NewOpaqueID(), destination
	out.Status, out.AttemptID, out.AttemptedAt, out.Cause = "pending", "", time.Time{}, ""
	out.ObservedConfigRevision, out.CredentialGeneration = 0, 0
	out.RemoteMessageIDs, out.NextAttemptAt = []string{}, time.Time{}
	out.Chunks, out.ProjectionRev = chunks, projection.Revision
	for i := range out.Chunks {
		out.Chunks[i].Nonce = discordChunkNonce(out.DeliveryID, i)
	}
	out.CreatedAt, out.UpdatedAt = now, now
	// ThroughSequence stays at N. CursorStartSequence records M separately.
	projection.RemoteIDs, projection.Finished, projection.AttachmentID = []string{}, final, original.AttachmentID
	line := discordRerouteLine{discordDeliveredLine: newDiscordDeliveredLine(out, nil, cursorStart, true), OldDeliveryID: deliveryID,
		CommandID: commandID, Final: final}
	for _, chunk := range out.Chunks {
		line.ChunkNonces = append(line.ChunkNonces, chunk.Nonce)
	}
	reservation := &discordRerouteReservation{delivery: out, line: line, projection: projection}
	if err := reserveDiscordReroute(commandID, deliveryID, reservation); err != nil {
		return seam.DiscordDelivery{}, err
	}
	if err := appendDiscordRerouteLineContext(ctx, deliveryID, out, commandID, cursorStart, final); err != nil {
		// The person's reroute is decided here, in memory; only its transcript
		// line is missing, and that is retried in the background.
		reservation.err = err
		s.warnRerouteLineUnsaved(reservation, err)
	}
	return s.applyDiscordReroute(commandID, reservation)
}

func (s *Store) warnRerouteLineUnsaved(reservation *discordRerouteReservation, cause error) {
	s.log.Warn("conversation.discord.reroute_line_unsaved", "module", "conversation", "delivery_id", reservation.delivery.DeliveryID,
		"old_delivery_id", reservation.line.OldDeliveryID, "command_id", reservation.line.CommandID, "cause", cause.Error(),
		"effect", "the reroute is applied from memory; its transcript line is retried in the background")
	s.startDiscordRerouteFactSettle(reservation, cause)
}

// applyDiscordReroute applies a reservation. A reroute that cannot be applied
// releases its reservation, so nothing stays blocked behind it.
func (s *Store) applyDiscordReroute(commandID seam.OpaqueID, reservation *discordRerouteReservation) (seam.DiscordDelivery, error) {
	out, err := applyDiscordRerouteReservation(commandID, reservation)
	if err != nil {
		releaseDiscordRerouteReservation(commandID, reservation)
		s.log.Warn("conversation.discord.reroute_not_applied", "module", "conversation", "command_id", commandID,
			"old_delivery_id", reservation.line.OldDeliveryID, "cause", err.Error())
	}
	return out, err
}

func cloneDiscordChunks(chunks []seam.DiscordRenderChunk) []seam.DiscordRenderChunk {
	out := make([]seam.DiscordRenderChunk, len(chunks))
	for i, chunk := range chunks {
		out[i] = chunk
		out[i].Attachments = append([]seam.DiscordRenderAttachment(nil), chunk.Attachments...)
	}
	return out
}

func nextDiscordProjectionRevision(st *discordMemory, key discordCursorKey, prior int64) int64 {
	for projectionKey, projection := range st.projections {
		if projectionKey.endpoint == key.endpoint && projectionKey.integration == key.integration && projectionKey.conversation == key.conversation &&
			projectionKey.binding == key.binding && projection.Revision > prior {
			prior = projection.Revision
		}
	}
	return prior + 1
}
