package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sameDiscordDelivery(saved, next seam.DiscordDelivery) bool {
	if saved.DeliveryID != next.DeliveryID || saved.EndpointID != next.EndpointID || saved.AttachmentID != next.AttachmentID ||
		saved.ConversationID != next.ConversationID || saved.FrameID != next.FrameID || saved.Sequence != next.Sequence ||
		saved.OperationID != next.OperationID || saved.Destination != next.Destination || saved.ProjectionRev != next.ProjectionRev ||
		saved.ThroughSequence != next.ThroughSequence || len(next.Chunks) != len(saved.Chunks) || len(next.RemoteMessageIDs) < len(saved.RemoteMessageIDs) {
		return false
	}
	if !reflect.DeepEqual(saved.Chunks, next.Chunks) {
		return false
	}
	for i := range saved.RemoteMessageIDs {
		if saved.RemoteMessageIDs[i] != next.RemoteMessageIDs[i] {
			return false
		}
	}
	return true
}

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
	if !sameDiscordDelivery(saved, observed) {
		return catalogError(seam.CodeConversationActionConflict, "discord_delivery_changed", "The Discord delivery observation does not match its destination and render plan.")
	}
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
		if observed.ObservedConfigRevision < saved.Destination.ConfigRev || observed.CredentialGeneration < 1 {
			return admissionProtocol("discord_attempt_identity_missing", "A Discord delivery attempt must record its observed configuration and credential generation.")
		}
		for _, a := range rec.attempts {
			if a.AttemptID == observed.AttemptID {
				return admissionProtocol("discord_attempt_reused", "This Discord attempt identity already belongs to another delivery attempt.")
			}
		}
		rec.attempts = append(rec.attempts, seam.DiscordDeliveryAttemptReceipt{AttemptID: observed.AttemptID, Status: "sending",
			ObservedConfigRevision: observed.ObservedConfigRevision, CredentialGeneration: observed.CredentialGeneration,
			RemoteMessageIDs: append([]string{}, observed.RemoteMessageIDs...), StartedAt: attempted})
	} else {
		matched := false
		for i := range rec.attempts {
			a := &rec.attempts[i]
			if a.AttemptID == observed.AttemptID && a.ObservedConfigRevision == observed.ObservedConfigRevision &&
				a.CredentialGeneration == observed.CredentialGeneration && a.Status == "sending" {
				a.Status, a.Cause, a.FinishedAt = observed.Status, observed.Cause, now
				a.RemoteMessageIDs = append([]string{}, observed.RemoteMessageIDs...)
				matched = true
			}
		}
		if !matched {
			return admissionProtocol("discord_attempt_observation_mismatch", "This Discord result does not match its in-flight attempt.")
		}
	}
	for _, id := range observed.RemoteMessageIDs {
		key := discordRouteKey{string(saved.Destination.IntegrationID), saved.Destination.BotID, saved.Destination.DMChannelID, id}
		if old, ok := st.messages[key]; ok && (old.conversation != saved.ConversationID || old.attachment != saved.AttachmentID) {
			return catalogError(seam.CodeConversationActionConflict, "discord_remote_message_reused", "A Discord message identity is already mapped to another conversation.")
		}
	}
	if observed.Status == "delivered" {
		// The delivered reply is the durable fact: a transcript line carrying
		// the remote message ids, written before the delivery counts as done.
		if err := appendDiscordDeliveredLine(saved, observed.RemoteMessageIDs); err != nil {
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
		return next == "pending" || next == "delivered" || next == "failed" || next == "uncertain"
	case "uncertain":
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

func discordNonce(id seam.OpaqueID, ordinal int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", string(id), ordinal)))
	return hex.EncodeToString(sum[:12])
}
