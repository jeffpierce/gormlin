package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendMessage durably prepares or exactly reuses one operation-scoped body.
// The result line publishes its pair. A retry retains the first assistant ID;
// a different operation can never inherit an abandoned generation's content.
func (f *TranscriptFiles) AppendMessage(ctx context.Context, message Message, generation int64, role, operationID string) (Message, TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	if operationID == "" {
		return Message{}, TranscriptFileRef{}, errors.New("prepared transcript message requires an operation; copied history uses AppendCopiedMessages")
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	message.Generation, message.Role, message.OperationID = generation, role, operationID
	entry := TranscriptFileMessage{
		MessageID: message.MessageID, ConversationID: message.ConversationID, Generation: generation,
		Role: role, OperationID: operationID, Outcome: message.Outcome, CreatedAt: message.CreatedAt.UTC(),
		Content: append(json.RawMessage(nil), message.Content...), InboxItems: append([]seam.InboxItem(nil), message.InboxItems...),
		AcceptedAt: message.AcceptedAt, WorkingTurns: message.WorkingTurns, Provenance: message.Provenance,
		AgentDefinition: message.AgentDefinition, FinalAssistantReport: message.FinalAssistantReport,
		SentKeyframe: message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), message.HostPromptAppends...),
	}
	line := transcriptFileLine{EntryID: operationMessageEntryID(message.ConversationID, operationID, generation, role), Kind: "message",
		ConversationGeneration: generation, OperationID: operationID, Role: role, At: message.CreatedAt.UTC(), Message: &entry}
	ref, err := f.appendLineContext(ctx, message.ConversationID, line)
	if err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	retained, err := f.preparedMessage(ctx, message.ConversationID, ref)
	return retained, ref, err
}

// AppendResult stores a complete terminal result as a JSONL body entry. The
// caller keeps the returned reference.
func (f *TranscriptFiles) AppendResult(ctx context.Context, conversationID, operationID string, generation int64,
	result json.RawMessage, sentKeyframe *string, appends []seam.HostPromptAppend) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	if len(result) == 0 || operationID == "" {
		return TranscriptFileRef{}, errors.New("conversation transcript result identity is incomplete")
	}
	line := transcriptFileLine{EntryID: resultEntryID(conversationID, operationID, generation), Kind: "result",
		ConversationGeneration: generation, OperationID: operationID,
		At: time.Now().UTC(), Result: append(json.RawMessage(nil), result...), SentKeyframe: sentKeyframe,
		HostPromptAppends: append([]seam.HostPromptAppend(nil), appends...)}
	return f.appendLineContext(ctx, conversationID, line)
}

// ReadEntry returns the transcript line a reference names.
func (f *TranscriptFiles) ReadEntry(ctx context.Context, conversationID string, ref TranscriptFileRef) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "read_entry")()
	state, _, transcriptID, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	if ref.TranscriptID != transcriptID {
		return nil, errors.New("conversation transcript reference belongs to another transcript")
	}
	line, ok := state.byID[ref.EntryID]
	if !ok {
		return nil, fmt.Errorf("conversation transcript entry %s is missing", ref.EntryID)
	}
	if line.Kind == "message" && line.Message != nil {
		projection, err := projectCommitted(conversationID, state.ordered)
		if err != nil {
			return nil, err
		}
		if !projection.entries[line.EntryID] {
			return nil, errors.New("conversation transcript message is not committed")
		}
		return append(json.RawMessage(nil), line.Message.Content...), nil
	}
	if line.Kind == "result" {
		return append(json.RawMessage(nil), line.Result...), nil
	}
	return nil, errors.New("conversation transcript reference has an unsupported entry kind")
}

// ReadMessage returns every field of the committed message line a reference
// names.
func (f *TranscriptFiles) ReadMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, err
	}
	defer f.lockConv(conversationID, "read_message")()
	state, _, transcriptID, err := f.state(conversationID)
	if err != nil {
		return Message{}, err
	}
	if ref.TranscriptID != transcriptID {
		return Message{}, errors.New("conversation transcript reference belongs to another transcript")
	}
	line, ok := state.byID[ref.EntryID]
	if !ok || line.Kind != "message" || line.Message == nil {
		return Message{}, fmt.Errorf("conversation transcript message entry %s is missing", ref.EntryID)
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return Message{}, err
	}
	if !projection.entries[line.EntryID] {
		return Message{}, errors.New("conversation transcript message is not committed")
	}
	return detachedMessage(line.Message)
}
