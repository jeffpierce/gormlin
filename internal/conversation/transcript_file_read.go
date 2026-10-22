package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func hydrateTranscriptMessagesFromFiles(ctx context.Context, l *ledger.Ledger, files *TranscriptFiles, transcript *Transcript) error {
	read, err := l.BeginRead(ctx)
	if err != nil {
		return fmt.Errorf("begin transcript file reference read: %w", err)
	}
	defer read.Close()
	return hydrateTranscriptMessagesFromReader(ctx, read, files, transcript)
}

func hydrateTranscriptMessagesFromReader(ctx context.Context, read catalogReader, files *TranscriptFiles, transcript *Transcript) error {
	for i := range transcript.Messages {
		message := &transcript.Messages[i]
		ref, err := readTranscriptRef(ctx, read, message.ConversationID, "message", message.MessageID)
		if err != nil {
			return fmt.Errorf("load canonical transcript reference for message %s: %w", message.MessageID, err)
		}
		stored, err := files.ReadMessage(ctx, message.ConversationID, ref)
		if err != nil {
			return fmt.Errorf("load canonical transcript message %s: %w", message.MessageID, err)
		}
		if stored.Generation != message.Generation || stored.Role != message.Role || stored.MessageID != message.MessageID {
			return fmt.Errorf("canonical transcript coordinates disagree for message %s", message.MessageID)
		}
		// Outcome and admission time are operational journal projections.
		stored.Outcome, stored.AcceptedAt = message.Outcome, message.AcceptedAt
		if len(stored.InboxItems) == 0 {
			stored.InboxItems = message.InboxItems
		}
		if stored.Provenance == nil {
			stored.Provenance = message.Provenance
		}
		if stored.AgentDefinition == nil {
			stored.AgentDefinition = message.AgentDefinition
		}
		*message = stored
	}
	return nil
}

func hydrateResultFramesFromReader(ctx context.Context, read catalogReader, files *TranscriptFiles, frames []seam.ConversationFrame) error {
	if files == nil {
		return nil
	}
	for i := range frames {
		frame := &frames[i]
		if frame.EventKey != "result" {
			continue
		}
		ref, err := readTranscriptRef(ctx, read, string(frame.ConversationID), "result", string(frame.OperationID))
		if err != nil {
			return fmt.Errorf("load canonical result reference %s: %w", frame.OperationID, err)
		}
		payload, err := files.ReadEntry(ctx, string(frame.ConversationID), ref)
		if err != nil {
			return fmt.Errorf("load canonical result body %s: %w", frame.OperationID, err)
		}
		frame.Payload = payload
	}
	return nil
}
