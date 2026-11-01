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
			if a.AttemptID == receipt.AttemptID && a.Status == receipt.Status {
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
