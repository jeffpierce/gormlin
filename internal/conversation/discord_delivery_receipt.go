package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordDiscordDelivery applies a transport observation to the in-process
// delivery. A definitive delivery appends its transcript line (the durable
// fact) and only then advances the cursor.
func (s *Store) recordDiscordDelivery(observed seam.DiscordDelivery) error {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.deliveries[observed.DeliveryID]
	if rec == nil {
		return conversationMissing("discord_delivery_missing")
	}
	saved := rec.delivery
	if !validDiscordTransition(saved.Status, observed.Status) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_transition", "The Discord delivery cannot move from its saved state to this observation.")
	}
	if observed.Status == "delivered" && (len(observed.RemoteMessageIDs) < len(saved.Chunks) || hasEmptyDiscordID(observed.RemoteMessageIDs)) {
		return admissionProtocol("discord_delivery_receipt_incomplete", "A delivered Discord projection must retain every remote message identity.")
	}
	now := time.Now().UTC()
	attempted := observed.AttemptedAt
	if attempted.IsZero() {
		attempted = now
	}
	if observed.Status == "sending" {
		// The sending line is durable before the first create leaves, so a stop
		// in the middle of it is a known in-flight delivery after a restart.
		if err := appendDiscordSendingLine(saved, observed.AttemptID, rec.final); err != nil {
			return err
		}
		rec.attempts = append(rec.attempts, seam.DiscordDeliveryAttemptReceipt{AttemptID: observed.AttemptID, Status: "sending",
			ObservedConfigRevision: observed.ObservedConfigRevision, CredentialGeneration: observed.CredentialGeneration,
			RemoteMessageIDs: append([]string{}, observed.RemoteMessageIDs...), StartedAt: attempted})
	} else {
		for i := range rec.attempts {
			a := &rec.attempts[i]
			if a.AttemptID == observed.AttemptID && a.Status == "sending" {
				a.Status, a.Cause, a.FinishedAt = observed.Status, observed.Cause, now
				a.RemoteMessageIDs = append([]string{}, observed.RemoteMessageIDs...)
			}
		}
	}
	if observed.Status == "delivered" {
		// The delivered reply is the durable fact: a transcript line carrying
		// the remote message ids, written before the delivery counts as done.
		if err := appendDiscordDeliveredLine(saved, observed.RemoteMessageIDs); err != nil {
			return err
		}
	}
	if observed.Status == "failed" || observed.Status == "interrupted" || observed.Status == "pending" {
		// A failed or held attempt is a durable fact too, so the history shows
		// it after a restart.
		if err := appendDiscordAttemptLine(saved, observed.AttemptID, observed.Status, observed.Cause); err != nil {
			return err
		}
	}
	for _, id := range observed.RemoteMessageIDs {
		st.messages[discordRouteKey{string(saved.Destination.IntegrationID), saved.Destination.BotID, saved.Destination.DMChannelID, id}] =
			discordRoute{conversation: saved.ConversationID, attachment: saved.AttachmentID}
	}
	from := saved.Status
	rec.delivery.Status, rec.delivery.AttemptID, rec.delivery.AttemptedAt = observed.Status, observed.AttemptID, attempted
	rec.delivery.RemoteMessageIDs, rec.delivery.Cause, rec.delivery.UpdatedAt = append([]string{}, observed.RemoteMessageIDs...), observed.Cause, now
	rec.delivery.NextAttemptAt = time.Time{}
	if observed.Status == "pending" && !observed.NextAttemptAt.IsZero() {
		rec.delivery.NextAttemptAt = observed.NextAttemptAt.UTC()
	}
	if observed.Status == "delivered" {
		for k, p := range st.projections {
			if k.endpoint == saved.EndpointID && k.integration == saved.Destination.IntegrationID && k.conversation == saved.ConversationID &&
				k.operation == saved.OperationID && k.binding == saved.Destination.BindingRev && p.Revision == saved.ProjectionRev {
				p.RemoteIDs = append([]string{}, observed.RemoteMessageIDs...)
			}
		}
		if c := st.cursors[discordCursorKey{saved.EndpointID, saved.Destination.IntegrationID, saved.ConversationID, saved.Destination.BindingRev}]; c != nil && c.through <= saved.ThroughSequence {
			c.through = saved.ThroughSequence
		}
	}
	s.log.Info("conversation.discord.delivery_recorded", "module", "conversation", "delivery_id", saved.DeliveryID, "attempt_id", observed.AttemptID,
		"from_status", from, "to_status", observed.Status, "remote_message_count", len(observed.RemoteMessageIDs), "cause", observed.Cause)
	return nil
}

func validDiscordTransition(old, next string) bool {
	switch old {
	case "pending", "failed":
		return next == "sending"
	case "sending":
		return next == "pending" || next == "delivered" || next == "failed" || next == "interrupted"
	case "interrupted":
		return next == "delivered" || next == "failed"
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
