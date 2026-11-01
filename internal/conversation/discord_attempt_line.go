package conversation

import (
	"context"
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
	State string `json:"state"`
	Cause string `json:"cause,omitempty"`
	// ChunkNonces and Final are set on a sending line: the nonces the creates
	// go out with, and whether the delivery is the finished reply (which the
	// transcript's result can render again). RemoteMessageIDs on that line are
	// the messages the delivery edits in place.
	ChunkNonces []string `json:"chunk_nonces,omitempty"`
	Final       bool     `json:"final,omitempty"`
}

// appendDiscordAttemptLine makes a non-delivered attempt durable. It is
// durable when it returns.
func appendDiscordAttemptLine(delivery seam.DiscordDelivery, attemptID seam.OpaqueID, state, cause string) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record %s Discord attempt %s: %w", state, delivery.DeliveryID, err)
	}
	delivery.AttemptID = attemptID
	line := discordAttemptLine{discordDeliveredLine: newDiscordDeliveredLine(delivery, nil), State: state, Cause: cause}
	if err := files.AppendFact(context.Background(), string(delivery.ConversationID), factDiscordDeliveryAttempt, line); err != nil {
		return fmt.Errorf("conversation: record %s Discord attempt %s: %w", state, delivery.DeliveryID, err)
	}
	slog.Info("discord delivery attempt line appended", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
		"attempt_id", attemptID, "conversation_id", delivery.ConversationID, "state", state)
	return nil
}

// appendDiscordSendingLine makes the start of a send durable before its first
// REST create: the identity, the nonces and the messages it edits, never a
// body.
func appendDiscordSendingLine(delivery seam.DiscordDelivery, attemptID seam.OpaqueID, final bool) error {
	files, err := settledFiles()
	if err != nil {
		return fmt.Errorf("conversation: record sending Discord attempt %s: %w", delivery.DeliveryID, err)
	}
	delivery.AttemptID = attemptID
	line := discordAttemptLine{discordDeliveredLine: newDiscordDeliveredLine(delivery, delivery.RemoteMessageIDs), State: "sending", Final: final}
	for _, chunk := range delivery.Chunks {
		line.ChunkNonces = append(line.ChunkNonces, chunk.Nonce)
	}
	if err := files.AppendFact(context.Background(), string(delivery.ConversationID), factDiscordDeliveryAttempt, line); err != nil {
		return fmt.Errorf("conversation: record sending Discord attempt %s: %w", delivery.DeliveryID, err)
	}
	slog.Info("discord delivery attempt line appended", "module", "conversation", "receipt", true, "delivery_id", delivery.DeliveryID,
		"attempt_id", attemptID, "conversation_id", delivery.ConversationID, "state", "sending", "chunks", len(delivery.Chunks))
	return nil
}

// restoredAttemptState names what a rebuilt attempt line shows. A held
// attempt's retry lived in the process that ended, so after a restart it is an
// interrupted delivery, and the cause says so.
func restoredAttemptState(al discordAttemptLine) (status, cause string) {
	if al.State != "pending" {
		return al.State, al.Cause
	}
	note := "held for a retry when Gormlin stopped; the retry did not survive the restart"
	if al.Cause != "" {
		note = al.Cause + " (" + note + ")"
	}
	return "interrupted", note
}

// restoreDiscordHistory lists one transcript line in the delivery history. A
// delivered row is final: a later line never moves it back. It reports
// whether a new history row was made.
func restoreDiscordHistory(conversation seam.OpaqueID, at time.Time, dl discordDeliveredLine, status, cause string) bool {
	if dl.DeliveryID == "" {
		return false
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	receipt := seam.DiscordDeliveryAttemptReceipt{AttemptID: dl.AttemptID, Status: status, ObservedConfigRevision: dl.ConfigRev,
		RemoteMessageIDs: append([]string{}, dl.RemoteMessageIDs...), Cause: cause, StartedAt: at, FinishedAt: at}
	rec, ok := st.deliveries[dl.DeliveryID]
	// A row the running process made is its own authority; only a row rebuilt
	// from the transcript is moved by later lines, and never off delivered.
	if ok && (!rec.rebuilt || rec.delivery.Status == "delivered") {
		return false
	}
	if ok {
		for _, a := range rec.attempts {
			// A sending line is applied once per attempt: after a restart
			// settles the attempt, the same line read again must not reopen it.
			if a.AttemptID == receipt.AttemptID && (a.Status == receipt.Status || receipt.Status == "sending") {
				return false
			}
		}
	}
	if !ok {
		delivery := seam.DiscordDelivery{DeliveryID: dl.DeliveryID, EndpointID: dl.EndpointID, AttachmentID: dl.AttachmentID, ConversationID: conversation,
			FrameID: dl.FrameID, Sequence: dl.Sequence, OperationID: dl.OperationID,
			Destination: seam.DiscordDestination{IntegrationID: dl.IntegrationID, BotID: dl.BotID, OperatorID: dl.OperatorID, DMChannelID: dl.DMChannelID,
				BindingRev: dl.BindingRev, ConfigRev: dl.ConfigRev},
			ProjectionRev: dl.ProjectionRev, ThroughSequence: dl.ThroughSequence, Chunks: []seam.DiscordRenderChunk{}, CreatedAt: at}
		rec = &discordRecord{delivery: delivery, attempts: []seam.DiscordDeliveryAttemptReceipt{}, created: at, rebuilt: true}
		st.deliveries[dl.DeliveryID] = rec
	}
	rec.delivery.Status, rec.delivery.Cause, rec.delivery.AttemptID = status, cause, dl.AttemptID
	rec.delivery.AttemptedAt, rec.delivery.UpdatedAt = at, at
	rec.delivery.RemoteMessageIDs = append([]string{}, dl.RemoteMessageIDs...)
	rec.delivery.NextAttemptAt = time.Time{}
	rec.attempts = append(rec.attempts, receipt)
	return !ok
}
