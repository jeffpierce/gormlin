package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type discordProjection struct {
	OperationID     seam.OpaqueID
	AttachmentID    seam.OpaqueID
	ThroughSequence int64
	Revision        int64
	Content         string
	Attachments     []seam.DiscordRenderAttachment
	RemoteIDs       []string
	Finished        bool
	Frame           seam.ConversationFrame
}

func validateDiscordDestination(d seam.DiscordDestination) error {
	if d.IntegrationID == "" || d.BotID == "" || d.OperatorID == "" || d.DMChannelID == "" || d.BindingRev < 1 || d.ConfigRev < 1 {
		return admissionProtocol("discord_destination_invalid", "Discord frame delivery requires an exact bound destination and observed revisions.")
	}
	return nil
}

func ensureDiscordCursorTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination,
	conversationID seam.OpaqueID) (seam.ConversationAttachment, int64, error) {
	attachment, err := openAttachmentTx(ctx, tx, endpoint, conversationID)
	if err != nil {
		return attachment, 0, err
	}
	var currentConversation, bot, operator, channel string
	var binding int64
	err = tx.QueryRow(ctx, `SELECT conversation_id,bot_id,operator_id,dm_channel_id,binding_revision
		FROM discord_delivery_cursors WHERE endpoint_id=? AND integration_id=? AND active=1`,
		string(endpoint.EndpointID), string(d.IntegrationID)).Scan(&currentConversation, &bot, &operator, &channel, &binding)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return attachment, 0, err
	}
	if err == nil && (currentConversation != string(conversationID) || bot != d.BotID || operator != d.OperatorID || channel != d.DMChannelID || binding != d.BindingRev) {
		if _, err = tx.Exec(ctx, `UPDATE discord_delivery_cursors SET active=0,updated_at=? WHERE endpoint_id=? AND integration_id=? AND active=1`,
			time.Now().UTC().Format(time.RFC3339Nano), string(endpoint.EndpointID), string(d.IntegrationID)); err != nil {
			return attachment, 0, err
		}
	}
	var through int64
	err = tx.QueryRow(ctx, `SELECT through_sequence FROM discord_delivery_cursors WHERE endpoint_id=? AND integration_id=? AND conversation_id=? AND binding_revision=?`,
		string(endpoint.EndpointID), string(d.IntegrationID), string(conversationID), d.BindingRev).Scan(&through)
	if errors.Is(err, sql.ErrNoRows) {
		if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(conversation_sequence),0) FROM conversation_frames WHERE conversation_id=?`, string(conversationID)).Scan(&through); err != nil {
			return attachment, 0, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO discord_delivery_cursors(endpoint_id,integration_id,conversation_id,attachment_id,bot_id,operator_id,dm_channel_id,
			binding_revision,config_revision,start_sequence,through_sequence,active,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,1,?)`,
			string(endpoint.EndpointID), string(d.IntegrationID), string(conversationID), string(attachment.AttachmentID), d.BotID, d.OperatorID,
			d.DMChannelID, d.BindingRev, d.ConfigRev, through, through, time.Now().UTC().Format(time.RFC3339Nano))
		return attachment, through, err
	}
	if err != nil {
		return attachment, 0, err
	}
	_, err = tx.Exec(ctx, `UPDATE discord_delivery_cursors SET attachment_id=?,config_revision=?,active=1,updated_at=?
		WHERE endpoint_id=? AND integration_id=? AND conversation_id=? AND binding_revision=?`,
		string(attachment.AttachmentID), d.ConfigRev, time.Now().UTC().Format(time.RFC3339Nano), string(endpoint.EndpointID),
		string(d.IntegrationID), string(conversationID), d.BindingRev)
	return attachment, through, err
}

func readDiscordPendingTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination) (*seam.DiscordDelivery, error) {
	var id seam.OpaqueID
	err := tx.QueryRow(ctx, `SELECT delivery_id FROM discord_frame_deliveries WHERE endpoint_id=? AND integration_id=?
		AND bot_id=? AND operator_id=? AND dm_channel_id=? AND binding_revision=?
		AND status='pending' AND (next_attempt_at IS NULL OR next_attempt_at<=?) ORDER BY created_at,delivery_id LIMIT 1`,
		string(endpoint.EndpointID), string(d.IntegrationID), d.BotID, d.OperatorID, d.DMChannelID, d.BindingRev,
		time.Now().UTC().Format(time.RFC3339Nano)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	delivery, err := readDiscordDeliveryTx(ctx, tx, id)
	return &delivery, err
}

func readDiscordProjectionTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination,
	conversationID seam.OpaqueID, cursorThrough int64) (discordProjection, bool, error) {
	var p discordProjection
	var ids string
	err := tx.QueryRow(ctx, `SELECT operation_id,through_sequence,projection_revision,content,remote_message_ids_json,finished
		FROM discord_stream_projections WHERE endpoint_id=? AND integration_id=? AND conversation_id=? AND binding_revision=? AND finished=0 AND through_sequence>=?
		ORDER BY through_sequence DESC LIMIT 1`, string(endpoint.EndpointID), string(d.IntegrationID), string(conversationID), d.BindingRev, cursorThrough).
		Scan(&p.OperationID, &p.ThroughSequence, &p.Revision, &p.Content, &ids, &p.Finished)
	if errors.Is(err, sql.ErrNoRows) {
		return discordProjection{ThroughSequence: cursorThrough, RemoteIDs: []string{}}, false, nil
	}
	if err != nil {
		return p, false, err
	}
	if err = json.Unmarshal([]byte(ids), &p.RemoteIDs); err != nil {
		return p, false, err
	}
	if p.RemoteIDs == nil {
		p.RemoteIDs = []string{}
	}
	return p, true, nil
}

func readDiscordFramesTx(ctx context.Context, tx *ledger.WriteTx, attachment seam.ConversationAttachment, after int64, limit int) ([]seam.ConversationFrame, error) {
	rows, err := tx.Query(ctx, `SELECT frame_id,conversation_id,conversation_sequence,operation_id,schema_version,event_key,payload_json,created_at
		FROM conversation_frames WHERE conversation_id=? AND conversation_sequence>? ORDER BY conversation_sequence LIMIT ?`,
		string(attachment.ConversationID), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	frames := make([]seam.ConversationFrame, 0, limit)
	for rows.Next() {
		frame, scanErr := scanFrame(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		frames = append(frames, frame)
	}
	return frames, rows.Err()
}

func projectDiscordFrames(p discordProjection, frames []seam.ConversationFrame) discordProjection {
	for _, frame := range frames {
		if p.OperationID != "" && frame.OperationID != p.OperationID {
			break
		}
		p.OperationID = frame.OperationID
		p.ThroughSequence = frame.ConversationSequence
		if frame.SchemaVersion == seam.SchemaHostPromptMetadata || frame.EventKey == "host-sent-keyframe" {
			continue
		}
		p.Frame = frame
		switch frame.SchemaVersion {
		case seam.SchemaStreamEvent:
			var event seam.StreamEvent
			if json.Unmarshal(frame.Payload, &event) != nil {
				p.Content += "\n[Unreadable conversation event]"
				continue
			}
			if event.EventType == seam.StreamContentDelta && event.Delta != nil {
				p.Content += discordText(event.Delta)
			}
		case seam.SchemaResult:
			var result seam.Result
			if json.Unmarshal(frame.Payload, &result) != nil {
				p.Content += "\n[The conversation result could not be read]"
			} else if result.Response != nil {
				p.Content = discordText(result.Response)
				p.Attachments = discordAttachments(result.Response)
			}
			p.Finished = true
		case seam.SchemaErrorEvent:
			p.Content += "\n[The agent could not complete this message.]"
			p.Finished = true
		}
	}
	return p
}

func saveDiscordProjectionTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination,
	conversationID seam.OpaqueID, p discordProjection, exists bool) error {
	ids, err := json.Marshal(p.RemoteIDs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_stream_projections(endpoint_id,integration_id,conversation_id,operation_id,binding_revision,
		through_sequence,projection_revision,content,remote_message_ids_json,finished,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(endpoint_id,integration_id,conversation_id,operation_id,binding_revision) DO UPDATE SET through_sequence=excluded.through_sequence,
		projection_revision=excluded.projection_revision,content=excluded.content,remote_message_ids_json=excluded.remote_message_ids_json,
		finished=excluded.finished,updated_at=excluded.updated_at`, string(endpoint.EndpointID), string(d.IntegrationID), string(conversationID),
		string(p.OperationID), d.BindingRev, p.ThroughSequence, p.Revision, p.Content, string(ids), p.Finished, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func createDiscordDeliveryTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination,
	conversationID seam.OpaqueID, p discordProjection) (seam.DiscordDelivery, error) {
	p.Revision++
	deliveryID := seam.NewOpaqueID()
	content := p.Content
	if p.Finished && content == "" {
		content = "The message completed without a text response."
	}
	chunks := discordChunks(content, deliveryID)
	for _, attachment := range p.Attachments {
		label := attachment.Filename
		if label == "" {
			label = "file"
		}
		ordinal := len(chunks)
		chunks = append(chunks, seam.DiscordRenderChunk{Ordinal: ordinal, Nonce: discordChunkNonce(deliveryID, ordinal), Content: "Attachment: " + label, Attachments: []seam.DiscordRenderAttachment{attachment}})
	}
	delivery := seam.DiscordDelivery{DeliveryID: deliveryID, EndpointID: endpoint.EndpointID, AttachmentID: p.AttachmentID,
		ConversationID: conversationID, FrameID: p.Frame.FrameID, Sequence: p.Frame.ConversationSequence,
		OperationID: p.OperationID, Destination: d, ProjectionRev: p.Revision, ThroughSequence: p.ThroughSequence,
		Chunks: chunks, RemoteMessageIDs: p.RemoteIDs, Status: "pending"}
	if delivery.AttachmentID == "" {
		return delivery, fmt.Errorf("conversation: Discord delivery has no retained attachment")
	}
	chunksJSON, err := json.Marshal(chunks)
	if err != nil {
		return delivery, err
	}
	remoteJSON, err := json.Marshal(p.RemoteIDs)
	if err != nil {
		return delivery, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO discord_frame_deliveries(delivery_id,endpoint_id,integration_id,attachment_id,conversation_id,frame_id,conversation_sequence,
		operation_id,bot_id,operator_id,dm_channel_id,binding_revision,config_revision,projection_revision,through_sequence,chunks_json,remote_message_ids_json,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'pending',?,?)`, string(delivery.DeliveryID), string(endpoint.EndpointID), string(d.IntegrationID),
		string(delivery.AttachmentID), string(conversationID), string(delivery.FrameID), delivery.Sequence, string(p.OperationID), d.BotID,
		d.OperatorID, d.DMChannelID, d.BindingRev, d.ConfigRev, p.Revision, p.ThroughSequence, string(chunksJSON), string(remoteJSON),
		time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return delivery, err
	}
	if err = saveDiscordProjectionTx(ctx, tx, endpoint, d, conversationID, p, true); err != nil {
		return delivery, err
	}
	return delivery, nil
}

func discordChunks(content string, deliveryID seam.OpaqueID) []seam.DiscordRenderChunk {
	const chunkLimit = 1900
	runes := []rune(content)
	chunks := make([]seam.DiscordRenderChunk, 0, (len(runes)+chunkLimit-1)/chunkLimit)
	for start, ordinal := 0, 0; start < len(runes); ordinal++ {
		end := start + chunkLimit
		if end > len(runes) {
			end = len(runes)
		}
		body := string(runes[start:end])
		chunks = append(chunks, seam.DiscordRenderChunk{Ordinal: ordinal, Nonce: discordChunkNonce(deliveryID, ordinal), Content: body})
		start = end
	}
	return chunks
}

func discordChunkNonce(deliveryID seam.OpaqueID, ordinal int) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", string(deliveryID), ordinal)))
	return hex.EncodeToString(digest[:12])
}
