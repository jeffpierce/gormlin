package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// factDiscordDeliveryAttempt is a failed, interrupted or held delivery
// attempt: the discord_delivered identity plus its state and cause, never the
// message body.
const factDiscordDeliveryAttempt = "discord_delivery_attempt"

type discordAttemptLine struct {
	discordDeliveredLine
	State       string   `json:"state"`
	Cause       string   `json:"cause,omitempty"`
	ChunkNonces []string `json:"chunk_nonces,omitempty"`
	Final       bool     `json:"final,omitempty"`
}

// appendDiscordAttemptLine records a transport outcome and its confirmed
// remote IDs. A 429 pending row also keeps the backoff so only that known
// rejection can be retried after restart.
func appendDiscordAttemptLine(delivery seam.DiscordDelivery, attemptID seam.OpaqueID, state, cause string,
	remoteIDs []string, nextAttemptAt time.Time, cursorStart int64, cursorStartKnown bool, final bool, nonces []string) error {
	return appendDiscordAttemptLineContext(context.Background(), delivery, attemptID, state, cause, remoteIDs, nextAttemptAt, cursorStart, cursorStartKnown, final, nonces)
}

func appendDiscordAttemptLineContext(ctx context.Context, delivery seam.DiscordDelivery, attemptID seam.OpaqueID, state, cause string,
	remoteIDs []string, nextAttemptAt time.Time, cursorStart int64, cursorStartKnown bool, final bool, nonces []string) error {
	ctx = context.WithoutCancel(ctx)
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record %s Discord attempt %s: %w", state, delivery.DeliveryID, err)
	}
	delivery.AttemptID, delivery.NextAttemptAt = attemptID, nextAttemptAt
	delivery.RemoteMessageIDs = append([]string{}, remoteIDs...)
	line := discordAttemptLine{discordDeliveredLine: newDiscordDeliveredLine(delivery, remoteIDs, cursorStart, cursorStartKnown, final), State: state, Cause: cause,
		Final: final, ChunkNonces: append([]string(nil), nonces...)}
	if err := files.AppendFact(ctx, string(delivery.ConversationID), factDiscordDeliveryAttempt, line); err != nil {
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, string(delivery.ConversationID), factDiscordDeliveryAttempt, line, err, files); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, string(delivery.ConversationID))
			slog.Warn("discord attempt line append reconciled", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
				"attempt_id", attemptID, "state", state, "remote_message_count", len(remoteIDs))
			return nil
		} else if reconcileErr != nil {
			return errors.Join(fmt.Errorf("conversation: record %s Discord attempt %s: %w", state, delivery.DeliveryID, err), reconcileErr)
		}
		return fmt.Errorf("conversation: record %s Discord attempt %s: %w", state, delivery.DeliveryID, err)
	}
	slog.Info("discord delivery attempt line appended", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
		"attempt_id", attemptID, "conversation_id", delivery.ConversationID, "state", state, "remote_message_count", len(remoteIDs))
	return nil
}

// appendDiscordSendingLine makes the start of a send durable before its first
// REST create: the identity, nonces, cursor boundary and known remote IDs, never
// a body.
func appendDiscordSendingLine(delivery seam.DiscordDelivery, attemptID seam.OpaqueID, final bool, cursorStart int64, cursorStartKnown ...bool) error {
	return appendDiscordSendingLineContext(context.Background(), delivery, attemptID, final, cursorStart, cursorStartKnown...)
}

func appendDiscordSendingLineContext(ctx context.Context, delivery seam.DiscordDelivery, attemptID seam.OpaqueID, final bool, cursorStart int64, cursorStartKnown ...bool) error {
	ctx = context.WithoutCancel(ctx)
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record sending Discord attempt %s: %w", delivery.DeliveryID, err)
	}
	delivery.AttemptID = attemptID
	known := cursorStart != 0
	if len(cursorStartKnown) > 0 {
		known = cursorStartKnown[0]
	}
	line := discordAttemptLine{discordDeliveredLine: newDiscordDeliveredLine(delivery, delivery.RemoteMessageIDs, cursorStart, known, final), State: "sending", Final: final}
	for _, chunk := range delivery.Chunks {
		line.ChunkNonces = append(line.ChunkNonces, chunk.Nonce)
	}
	if err := files.AppendFact(ctx, string(delivery.ConversationID), factDiscordDeliveryAttempt, line); err != nil {
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, string(delivery.ConversationID), factDiscordDeliveryAttempt, line, err, files); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, string(delivery.ConversationID))
			slog.Warn("discord sending line append reconciled", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
				"attempt_id", attemptID, "remote_message_count", len(delivery.RemoteMessageIDs))
			return nil
		} else if reconcileErr != nil {
			return errors.Join(fmt.Errorf("conversation: record sending Discord attempt %s: %w", delivery.DeliveryID, err), reconcileErr)
		}
		return fmt.Errorf("conversation: record sending Discord attempt %s: %w", delivery.DeliveryID, err)
	}
	slog.Info("discord delivery attempt line appended", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
		"attempt_id", attemptID, "conversation_id", delivery.ConversationID, "state", "sending", "chunks", len(delivery.Chunks))
	return nil
}

// restoredAttemptState keeps a retry only when the transcript proves Discord
// rejected the request with a rate limit and the backoff survived. Old pending
// facts without a deadline are conservative interrupted outcomes.
func restoredAttemptState(al discordAttemptLine) (status, cause string) {
	if al.State != "pending" || !al.NextAttemptAt.IsZero() {
		return al.State, al.Cause
	}
	note := "held for a retry when Gormlin stopped, but its backoff was not retained"
	if al.Cause != "" {
		note = al.Cause + " (" + note + ")"
	}
	return "interrupted", note
}

// restoreDiscordHistory lists one transcript line in delivery history. A
// sending and its terminal line share one attempt receipt, and delivered is
// never downgraded by a later line.
func restoreDiscordHistory(conversation seam.OpaqueID, at time.Time, dl discordDeliveredLine, status, cause string) bool {
	if dl.DeliveryID == "" {
		return false
	}
	st := discordState
	st.mu.Lock()
	rec, ok := st.deliveries[dl.DeliveryID]
	if ok && (!rec.rebuilt || rec.delivery.Status == "delivered") {
		st.mu.Unlock()
		return false
	}
	if !ok {
		delivery := seam.DiscordDelivery{DeliveryID: dl.DeliveryID, EndpointID: dl.EndpointID, AttachmentID: dl.AttachmentID, ConversationID: conversation,
			FrameID: dl.FrameID, Sequence: dl.Sequence, OperationID: dl.OperationID,
			Destination: seam.DiscordDestination{IntegrationID: dl.IntegrationID, BotID: dl.BotID, OperatorID: dl.OperatorID, DMChannelID: dl.DMChannelID,
				BindingRev: dl.BindingRev, ConfigRev: dl.ConfigRev},
			ProjectionRev: dl.ProjectionRev, ThroughSequence: dl.ThroughSequence, Chunks: []seam.DiscordRenderChunk{},
			RemoteMessageIDs: append([]string{}, dl.RemoteMessageIDs...), Status: status, Cause: cause, AttemptID: dl.AttemptID,
			ObservedConfigRevision: dl.ObservedConfigRevision, CredentialGeneration: dl.CredentialGeneration,
			NextAttemptAt: dl.NextAttemptAt, CreatedAt: at, UpdatedAt: at}
		rec = &discordRecord{delivery: delivery, attempts: []seam.DiscordDeliveryAttemptReceipt{}, created: at, rebuilt: true}
		st.deliveries[dl.DeliveryID] = rec
	}
	changed := false
	if dl.AttemptID != "" {
		receipt := seam.DiscordDeliveryAttemptReceipt{AttemptID: dl.AttemptID, Status: status,
			ObservedConfigRevision: observedRevision(dl), CredentialGeneration: dl.CredentialGeneration,
			RemoteMessageIDs: append([]string{}, dl.RemoteMessageIDs...), Cause: cause, StartedAt: at}
		if status != "sending" {
			receipt.FinishedAt = at
		}
		found := -1
		for i := range rec.attempts {
			if rec.attempts[i].AttemptID == dl.AttemptID {
				found = i
				break
			}
		}
		if found < 0 {
			rec.attempts = append(rec.attempts, receipt)
			changed = true
		} else if rec.attempts[found].Status == "sending" && status != "sending" {
			receipt.StartedAt = rec.attempts[found].StartedAt
			rec.attempts[found] = receipt
			changed = true
		} else if rec.attempts[found].Status == status && sameDiscordAttemptReceipt(rec.attempts[found], receipt) {
			st.mu.Unlock()
			return false
		} else if rec.attempts[found].Status != "delivered" && status != "sending" {
			receipt.StartedAt = rec.attempts[found].StartedAt
			rec.attempts[found] = receipt
			changed = true
		}
	}
	rec.final = dl.FinalProjection
	rec.delivery.Status, rec.delivery.Cause, rec.delivery.AttemptID = status, cause, dl.AttemptID
	rec.delivery.AttemptedAt, rec.delivery.UpdatedAt = at, at
	if len(dl.RemoteMessageIDs) > 0 || status == "sending" {
		rec.delivery.RemoteMessageIDs = append([]string{}, dl.RemoteMessageIDs...)
	}
	rec.delivery.ObservedConfigRevision, rec.delivery.CredentialGeneration = dl.ObservedConfigRevision, dl.CredentialGeneration
	rec.delivery.NextAttemptAt = dl.NextAttemptAt
	cursorStart := dl.CursorStartSequence
	for _, id := range rec.delivery.RemoteMessageIDs {
		st.messages[discordRouteKey{string(dl.IntegrationID), dl.BotID, dl.DMChannelID, id}] = discordRoute{conversation: conversation, attachment: dl.AttachmentID}
	}
	st.mu.Unlock()
	if dl.CursorStartKnown {
		discordRerouteBook.mu.Lock()
		discordRerouteBook.starts[dl.DeliveryID] = cursorStart
		discordRerouteBook.mu.Unlock()
	}
	return changed || !ok
}

func observedRevision(dl discordDeliveredLine) int64 {
	if dl.ObservedConfigRevision != 0 {
		return dl.ObservedConfigRevision
	}
	return dl.ConfigRev
}

func sameDiscordAttemptReceipt(a, b seam.DiscordDeliveryAttemptReceipt) bool {
	if a.AttemptID != b.AttemptID || a.Status != b.Status || a.ObservedConfigRevision != b.ObservedConfigRevision ||
		a.CredentialGeneration != b.CredentialGeneration || a.Cause != b.Cause || !a.StartedAt.Equal(b.StartedAt) || !a.FinishedAt.Equal(b.FinishedAt) ||
		len(a.RemoteMessageIDs) != len(b.RemoteMessageIDs) {
		return false
	}
	for i := range a.RemoteMessageIDs {
		if a.RemoteMessageIDs[i] != b.RemoteMessageIDs[i] {
			return false
		}
	}
	return true
}

// noteRebuiltSending keeps the nonces, projection boundary and cursor start of
// an in-flight row. Recovery marks it interrupted and never resends it.
func noteRebuiltSending(al discordAttemptLine) {
	st := discordState
	st.mu.Lock()
	if rec := st.deliveries[al.DeliveryID]; rec != nil && rec.rebuilt && rec.delivery.Status == "sending" {
		rec.nonces, rec.final = append([]string(nil), al.ChunkNonces...), al.Final
		rec.delivery.RemoteMessageIDs = append([]string{}, al.RemoteMessageIDs...)
		rec.delivery.ObservedConfigRevision, rec.delivery.CredentialGeneration = al.ObservedConfigRevision, al.CredentialGeneration
	}
	st.mu.Unlock()
	if al.CursorStartKnown {
		discordRerouteBook.mu.Lock()
		discordRerouteBook.starts[al.DeliveryID] = al.CursorStartSequence
		discordRerouteBook.mu.Unlock()
	}
}
