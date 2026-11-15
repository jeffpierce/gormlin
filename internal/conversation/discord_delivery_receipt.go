package conversation

import (
	"context"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordDiscordDelivery accepts only an observation of the exact active
// attempt. It persists the local fact before publishing a changed in-memory
// state. If persistence remains uncertain, the observed remote outcome and IDs
// are still retained in memory so this process cannot falsely retry it.
func (s *Store) recordDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint, observed seam.DiscordDelivery) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	discordProjectionCreationMu.Lock()
	defer discordProjectionCreationMu.Unlock()
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.deliveries[observed.DeliveryID]
	if rec == nil {
		return conversationMissing("discord_delivery_missing")
	}
	saved := rec.delivery
	if !sameDiscordDeliveryIdentity(saved, observed) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_identity", "The Discord observation does not match the immutable delivery projection.")
	}
	if pending := discordRerouteBook.outcomes[observed.DeliveryID]; pending != nil {
		if !sameDiscordObservation(pending.observed, observed) {
			return catalogError(seam.CodeConversationActionConflict, "discord_delivery_receipt_pending", "A different Discord outcome is awaiting local transcript reconciliation.")
		}
		if err := reconcileDiscordOutcome(ctx, pending); err != nil {
			return err
		}
		delete(discordRerouteBook.outcomes, observed.DeliveryID)
		applyDiscordObservedOutcome(st, discordRerouteBook.to, discordRerouteBook.byOld, discordRerouteBook.starts,
			rec, endpoint, pending.observed, pending.observed.Cause, time.Now().UTC())
		return nil
	}
	if observed.Status == "sending" {
		if saved.Status == "sending" && saved.AttemptID == observed.AttemptID && sameDiscordAttemptStart(saved, observed) {
			return nil
		}
		if saved.Status != "pending" || (!saved.NextAttemptAt.IsZero() && saved.NextAttemptAt.After(time.Now())) {
			return catalogError(seam.CodeConversationActionConflict, "discord_delivery_attempt_stale", "This Discord delivery is not ready for a new attempt.")
		}
		if observed.AttemptID == saved.AttemptID || discordAttemptSeen(rec, observed.AttemptID) || !discordRemoteIDsExtend(saved.RemoteMessageIDs, observed.RemoteMessageIDs) {
			return catalogError(seam.CodeConversationActionConflict, "discord_delivery_attempt_stale", "A Discord retry needs a fresh attempt identity and must retain every confirmed remote message.")
		}
		attempted := observed.AttemptedAt
		if attempted.IsZero() {
			attempted = time.Now().UTC()
		}
		start, startKnown := discordRerouteBook.starts[observed.DeliveryID]
		lineDelivery := saved
		lineDelivery.AttemptID, lineDelivery.AttemptedAt = observed.AttemptID, attempted
		lineDelivery.ObservedConfigRevision, lineDelivery.CredentialGeneration = observed.ObservedConfigRevision, observed.CredentialGeneration
		lineDelivery.RemoteMessageIDs = append([]string{}, observed.RemoteMessageIDs...)
		if err := appendDiscordSendingLineContext(ctx, lineDelivery, observed.AttemptID, rec.final, start, startKnown); err != nil {
			return err
		}
		rec.attempts = append(rec.attempts, seam.DiscordDeliveryAttemptReceipt{AttemptID: observed.AttemptID, Status: "sending",
			ObservedConfigRevision: observed.ObservedConfigRevision, CredentialGeneration: observed.CredentialGeneration,
			RemoteMessageIDs: append([]string{}, observed.RemoteMessageIDs...), StartedAt: attempted})
		rec.delivery.Status, rec.delivery.AttemptID, rec.delivery.AttemptedAt = "sending", observed.AttemptID, attempted
		rec.delivery.ObservedConfigRevision, rec.delivery.CredentialGeneration = observed.ObservedConfigRevision, observed.CredentialGeneration
		rec.delivery.RemoteMessageIDs, rec.delivery.Cause = append([]string{}, observed.RemoteMessageIDs...), ""
		rec.delivery.NextAttemptAt, rec.delivery.UpdatedAt = time.Time{}, time.Now().UTC()
		return nil
	}
	if saved.Status == observed.Status && saved.AttemptID == observed.AttemptID && sameDiscordObservedOutcome(saved, observed) {
		return nil
	}
	if (saved.Status != "sending" && saved.Status != "interrupted") || saved.AttemptID != observed.AttemptID ||
		!sameDiscordAttemptMetadata(saved, observed) || !discordRemoteIDsExtend(saved.RemoteMessageIDs, observed.RemoteMessageIDs) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_attempt_stale", "The Discord observation does not match the active delivery attempt.")
	}
	if observed.Status == "delivered" && (len(observed.RemoteMessageIDs) < len(saved.Chunks) || hasEmptyDiscordID(observed.RemoteMessageIDs)) {
		return admissionProtocol("discord_delivery_receipt_incomplete", "A delivered Discord projection must retain every remote message identity.")
	}
	now := time.Now().UTC()
	lineDelivery := saved
	lineDelivery.AttemptID = observed.AttemptID
	lineDelivery.ObservedConfigRevision, lineDelivery.CredentialGeneration = observed.ObservedConfigRevision, observed.CredentialGeneration
	lineDelivery.RemoteMessageIDs = append([]string{}, observed.RemoteMessageIDs...)
	lineDelivery.NextAttemptAt = observed.NextAttemptAt.UTC()
	start, startKnown := discordRerouteBook.starts[observed.DeliveryID]
	var appendErr error
	var outcomeReservation *discordOutcomeReservation
	if observed.Status == "delivered" {
		line := newDiscordDeliveredLine(lineDelivery, observed.RemoteMessageIDs, start, startKnown, rec.final)
		outcomeReservation = &discordOutcomeReservation{observed: observed, deliveredLine: &line, cursorStart: start, startKnown: startKnown}
		appendErr = appendDiscordDeliveredLineContext(ctx, lineDelivery, observed.RemoteMessageIDs, start, startKnown, rec.final)
	} else {
		line := discordAttemptLine{discordDeliveredLine: newDiscordDeliveredLine(lineDelivery, observed.RemoteMessageIDs, start, startKnown, rec.final),
			State: observed.Status, Cause: observed.Cause, Final: rec.final, ChunkNonces: deliveryNonces(saved.Chunks)}
		outcomeReservation = &discordOutcomeReservation{observed: observed, attemptLine: &line, cursorStart: start, startKnown: startKnown}
		appendErr = appendDiscordAttemptLineContext(ctx, lineDelivery, observed.AttemptID, observed.Status, observed.Cause,
			observed.RemoteMessageIDs, observed.NextAttemptAt, start, startKnown, rec.final, deliveryNonces(saved.Chunks))
	}
	cause := observed.Cause
	if appendErr != nil {
		cause = joinDiscordReceiptCause(cause, appendErr)
		outcomeReservation.err = appendErr
		discordRerouteBook.outcomes[observed.DeliveryID] = outcomeReservation
	}
	memoryObservation := observed
	if appendErr != nil {
		memoryObservation.Status, memoryObservation.NextAttemptAt = "interrupted", time.Time{}
	}
	applyDiscordObservedOutcome(st, discordRerouteBook.to, discordRerouteBook.byOld, discordRerouteBook.starts,
		rec, endpoint, memoryObservation, cause, now)
	if appendErr != nil {
		return appendErr
	}
	s.log.Info("conversation.discord.delivery_recorded", "module", "conversation", "delivery_id", saved.DeliveryID, "attempt_id", observed.AttemptID,
		"from_status", saved.Status, "to_status", observed.Status, "remote_message_count", len(observed.RemoteMessageIDs), "cause", cause)
	return nil
}

func sameDiscordDeliveryIdentity(a, b seam.DiscordDelivery) bool {
	return a.DeliveryID == b.DeliveryID && a.EndpointID == b.EndpointID && a.AttachmentID == b.AttachmentID &&
		a.ConversationID == b.ConversationID && a.FrameID == b.FrameID && a.Sequence == b.Sequence && a.OperationID == b.OperationID &&
		a.Destination == b.Destination && a.ProjectionRev == b.ProjectionRev && a.ThroughSequence == b.ThroughSequence && reflect.DeepEqual(a.Chunks, b.Chunks)
}

func sameDiscordAttemptStart(a, b seam.DiscordDelivery) bool {
	return a.ObservedConfigRevision == b.ObservedConfigRevision && a.CredentialGeneration == b.CredentialGeneration &&
		a.AttemptedAt.Equal(b.AttemptedAt) && discordRemoteIDsExtend(a.RemoteMessageIDs, b.RemoteMessageIDs) &&
		discordRemoteIDsExtend(b.RemoteMessageIDs, a.RemoteMessageIDs)
}

func sameDiscordAttemptMetadata(a, b seam.DiscordDelivery) bool {
	return a.ObservedConfigRevision == b.ObservedConfigRevision && a.CredentialGeneration == b.CredentialGeneration
}

func sameDiscordObservedOutcome(a, b seam.DiscordDelivery) bool {
	if a.Cause != b.Cause || !sameDiscordAttemptMetadata(a, b) || !a.NextAttemptAt.Equal(b.NextAttemptAt) ||
		!discordRemoteIDsExtend(a.RemoteMessageIDs, b.RemoteMessageIDs) || !discordRemoteIDsExtend(b.RemoteMessageIDs, a.RemoteMessageIDs) {
		return false
	}
	return true
}

func discordAttemptSeen(rec *discordRecord, id seam.OpaqueID) bool {
	for _, attempt := range rec.attempts {
		if attempt.AttemptID == id {
			return true
		}
	}
	return false
}

func discordRemoteIDsExtend(prior, next []string) bool {
	if len(next) < len(prior) {
		return false
	}
	for i := range prior {
		if prior[i] != next[i] {
			return false
		}
	}
	return true
}

func deliveryNonces(chunks []seam.DiscordRenderChunk) []string {
	out := make([]string, len(chunks))
	for i, chunk := range chunks {
		out[i] = chunk.Nonce
	}
	return out
}

func joinDiscordReceiptCause(cause string, err error) string {
	if cause == "" {
		return "Discord outcome observed, but its local transcript receipt could not be confirmed: " + err.Error()
	}
	return cause + " (local transcript receipt could not be confirmed: " + err.Error() + ")"
}

func applyDiscordObservedOutcome(st *discordMemory, reroutedTo, reroutedFrom map[seam.OpaqueID]seam.OpaqueID,
	starts map[seam.OpaqueID]int64, rec *discordRecord, endpoint seam.SurfaceEndpoint, observed seam.DiscordDelivery, cause string, now time.Time) {
	for i := range rec.attempts {
		attempt := &rec.attempts[i]
		if attempt.AttemptID == observed.AttemptID && attempt.Status != "delivered" {
			attempt.Status, attempt.Cause, attempt.FinishedAt = observed.Status, cause, now
			attempt.RemoteMessageIDs = append([]string{}, observed.RemoteMessageIDs...)
			break
		}
	}
	rec.delivery.Status, rec.delivery.AttemptID, rec.delivery.AttemptedAt = observed.Status, observed.AttemptID, observed.AttemptedAt
	rec.delivery.RemoteMessageIDs, rec.delivery.Cause, rec.delivery.UpdatedAt = append([]string{}, observed.RemoteMessageIDs...), cause, now
	rec.delivery.ObservedConfigRevision, rec.delivery.CredentialGeneration = observed.ObservedConfigRevision, observed.CredentialGeneration
	rec.delivery.NextAttemptAt = time.Time{}
	if observed.Status == "pending" && !observed.NextAttemptAt.IsZero() {
		rec.delivery.NextAttemptAt = observed.NextAttemptAt.UTC()
	}
	for _, id := range observed.RemoteMessageIDs {
		st.messages[discordRouteKey{string(rec.delivery.Destination.IntegrationID), rec.delivery.Destination.BotID, rec.delivery.Destination.DMChannelID, id}] =
			discordRoute{conversation: rec.delivery.ConversationID, attachment: rec.delivery.AttachmentID}
	}
	if observed.Status != "delivered" {
		return
	}
	for k, p := range st.projections {
		if k.endpoint == rec.delivery.EndpointID && k.integration == rec.delivery.Destination.IntegrationID && k.conversation == rec.delivery.ConversationID &&
			k.operation == rec.delivery.OperationID && k.binding == rec.delivery.Destination.BindingRev && p.Revision == rec.delivery.ProjectionRev {
			p.RemoteIDs = append([]string{}, observed.RemoteMessageIDs...)
			p.Finished = rec.final
		}
	}
	updateDiscordCursor(st, starts, endpoint, rec.delivery, rec.delivery.ThroughSequence)
	for id := observed.DeliveryID; reroutedFrom[id] != ""; {
		previous := reroutedFrom[id]
		old := st.deliveries[previous]
		if old == nil {
			break
		}
		updateDiscordCursor(st, starts, seam.SurfaceEndpoint{}, old.delivery, rec.delivery.ThroughSequence)
		if reroutedTo[previous] == "" {
			break
		}
		id = previous
	}
}

func updateDiscordCursor(st *discordMemory, starts map[seam.OpaqueID]int64, endpoint seam.SurfaceEndpoint, delivery seam.DiscordDelivery, through int64) {
	keys := []discordCursorKey{{delivery.EndpointID, delivery.Destination.IntegrationID, delivery.ConversationID, delivery.Destination.BindingRev}}
	if endpoint.EndpointID != "" {
		keys = append(keys, discordCursorKey{endpoint.EndpointID, delivery.Destination.IntegrationID, delivery.ConversationID, delivery.Destination.BindingRev})
	}
	for _, key := range keys {
		cursor := st.cursors[key]
		if cursor == nil {
			start, found := starts[delivery.DeliveryID]
			if !found {
				start = through
			}
			cursor = &discordCursor{attachment: delivery.AttachmentID, start: start, through: start, active: true}
			st.cursors[key] = cursor
		}
		if cursor.through <= through {
			cursor.through = through
		}
		if cursor.attachment == "" {
			cursor.attachment = delivery.AttachmentID
		}
	}
}

func validDiscordTransition(old, next string) bool {
	switch old {
	case "pending":
		return next == "sending"
	case "sending", "interrupted":
		return next == "pending" || next == "delivered" || next == "failed" || next == "interrupted"
	default:
		return false
	}
}

func hasEmptyDiscordID(ids []string) bool {
	for _, id := range ids {
		if id == "" {
			return true
		}
	}
	return false
}
