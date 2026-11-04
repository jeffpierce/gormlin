package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxDiscordBootResends bounds the deliveries one boot holds for a re-send.
const maxDiscordBootResends = 100

// RecoverDiscordDeliveries settles every delivery whose last transcript line
// is sending, that is, whose REST create was in flight when the process ended.
// A finished reply is re-rendered from the committed result and held pending;
// the host then sends it again with the nonces the sending line wrote, and
// Discord answers with the message the first create made or makes one. Any
// other delivery becomes interrupted, with the cause written to its transcript.
func (s *Store) RecoverDiscordDeliveries(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if _, _, _, err = files.RebuildDiscordRoutes(); err != nil {
		return err
	}
	st := discordState
	st.mu.Lock()
	var sending []seam.OpaqueID
	for id, rec := range st.deliveries {
		// A pending rebuilt row is a reroute written before the restart.
		if rec.delivery.Status == "sending" || (rec.delivery.Status == "pending" && rec.rebuilt) {
			sending = append(sending, id)
		}
	}
	st.mu.Unlock()
	for i, id := range sending {
		if i == maxDiscordBootResends {
			s.log.Warn("conversation.discord.resend_bound_reached", "effect", "deliveries past the bound are not resent at boot", "module", "conversation", "bound", maxDiscordBootResends, "deliveries", len(sending))
		}
		s.recoverSendingDelivery(ctx, files, id, i >= maxDiscordBootResends)
	}
	return nil
}

func (s *Store) recoverSendingDelivery(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID, overBound bool) {
	st := discordState
	st.mu.Lock()
	rec := st.deliveries[id]
	delivery, final, nonces := rec.delivery, rec.final, append([]string(nil), rec.nonces...)
	st.mu.Unlock()
	var chunks []seam.DiscordRenderChunk
	cause := ""
	what := "Gormlin stopped during the Discord request"
	if delivery.Status == "pending" {
		what = "Gormlin restarted before the rerouted Discord reply was sent"
	}
	switch {
	case overBound:
		cause = fmt.Sprintf("%s; more than %d deliveries were in flight, so this one was not sent again.", what, maxDiscordBootResends)
	case !final:
		cause = what + "; it carried a partial reply that cannot be rendered again, so it was not sent again."
	default:
		var err error
		if chunks, err = renderCommittedChunks(ctx, files, delivery, nonces); err != nil {
			cause = what + " and the committed reply could not be rendered again: " + err.Error()
		}
	}
	now := time.Now().UTC()
	if cause == "" {
		resend := what + "; it is sent again with the same nonces."
		st.mu.Lock()
		for i := range rec.attempts {
			if rec.attempts[i].Status == "sending" {
				rec.attempts[i].Status, rec.attempts[i].Cause, rec.attempts[i].FinishedAt = "interrupted", resend, now
			}
		}
		rec.delivery.Chunks, rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = chunks, "pending", resend, now
		rec.rebuilt, rec.resumed = false, true
		st.mu.Unlock()
		s.log.Info("conversation.discord.delivery_resend_held", "module", "conversation", "receipt", true, "delivery_id", id,
			"conversation_id", delivery.ConversationID, "operation_id", delivery.OperationID, "chunk_count", len(chunks),
			"integration_id", delivery.Destination.IntegrationID, "binding_revision", delivery.Destination.BindingRev)
		return
	}
	if err := appendDiscordAttemptLine(delivery, delivery.AttemptID, "interrupted", cause); err != nil {
		s.log.Error("conversation.discord.delivery_interrupted_unwritten", "module", "conversation", "delivery_id", id, "cause", err.Error())
	}
	st.mu.Lock()
	for i := range rec.attempts {
		if rec.attempts[i].Status == "sending" {
			rec.attempts[i].Status, rec.attempts[i].Cause, rec.attempts[i].FinishedAt = "interrupted", cause, now
		}
	}
	rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = "interrupted", cause, now
	st.mu.Unlock()
	s.log.Info("conversation.discord.delivery_interrupted", "module", "conversation", "delivery_id", id, "cause", cause)
}

// renderCommittedChunks renders the reply the transcript committed for the
// delivery's operation and gives the chunks the nonces the sending line wrote.
func renderCommittedChunks(ctx context.Context, files *TranscriptFiles, d seam.DiscordDelivery, nonces []string) ([]seam.DiscordRenderChunk, error) {
	ref, err := readTranscriptRef(ctx, string(d.ConversationID), "result", string(d.OperationID))
	if err != nil {
		return nil, err
	}
	payload, err := files.ReadEntry(ctx, string(d.ConversationID), ref)
	if err != nil {
		return nil, err
	}
	var result seam.Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, fmt.Errorf("the committed result is unreadable: %w", err)
	}
	var content string
	var attachments []seam.DiscordRenderAttachment
	if result.Response != nil {
		content, attachments = discordText(result.Response), discordAttachments(result.Response)
	}
	chunks := renderDiscordChunks(content, attachments, true, d.DeliveryID)
	if len(chunks) != len(nonces) {
		return nil, fmt.Errorf("the reply renders to %d messages, the interrupted send had %d", len(chunks), len(nonces))
	}
	for i := range chunks {
		chunks[i].Nonce = nonces[i]
	}
	return chunks, nil
}

// noteRebuiltSending keeps the nonces and finished flag of a rebuilt row whose
// last line is a sending one.
func noteRebuiltSending(al discordAttemptLine) {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	if rec := st.deliveries[al.DeliveryID]; rec != nil && rec.rebuilt && rec.delivery.Status == "sending" {
		rec.nonces, rec.final = append([]string(nil), al.ChunkNonces...), al.Final
	}
}
