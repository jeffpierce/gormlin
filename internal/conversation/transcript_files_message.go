package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendMessage durably appends or reuses one committed message line. Its
// stable key is conversation/generation/role, matching the domain's one pair
// per committed generation. On an assistant retry, it returns the first
// synced message ID instead of creating an orphan duplicate identity.
func (f *TranscriptFiles) AppendMessage(ctx context.Context, message Message, generation int64, role, operationID string) (Message, TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, TranscriptFileRef{}, err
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
	line := transcriptFileLine{EntryID: messageEntryID(message.ConversationID, generation, role), Kind: "message",
		ConversationGeneration: generation, OperationID: operationID, Role: role, At: message.CreatedAt.UTC(), Message: &entry}
	ref, err := f.appendLine(message.ConversationID, line)
	if err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	f.mu.Lock()
	stored := f.open[message.ConversationID].byID[ref.EntryID]
	f.mu.Unlock()
	if stored.Message == nil {
		return Message{}, TranscriptFileRef{}, errors.New("conversation transcript message reference is malformed")
	}
	return Message{
		MessageID: stored.Message.MessageID, ConversationID: stored.Message.ConversationID,
		Generation: stored.Message.Generation, Role: stored.Message.Role, OperationID: stored.Message.OperationID,
		Outcome: stored.Message.Outcome, CreatedAt: stored.Message.CreatedAt,
		Content: append(json.RawMessage(nil), stored.Message.Content...), InboxItems: append([]seam.InboxItem(nil), stored.Message.InboxItems...),
		AcceptedAt: stored.Message.AcceptedAt, WorkingTurns: stored.Message.WorkingTurns, Provenance: stored.Message.Provenance,
		AgentDefinition: stored.Message.AgentDefinition, FinalAssistantReport: stored.Message.FinalAssistantReport,
		SentKeyframe: stored.Message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), stored.Message.HostPromptAppends...),
	}, ref, nil
}

// AppendResult stores a complete terminal result as a JSONL body entry. The
// caller keeps the returned reference.
func (f *TranscriptFiles) AppendResult(ctx context.Context, conversationID, operationID string, generation int64,
	inputDigest string, result json.RawMessage, sentKeyframe *string, appends []seam.HostPromptAppend, accepted json.RawMessage) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	if len(result) == 0 || inputDigest == "" || operationID == "" {
		return TranscriptFileRef{}, errors.New("conversation transcript result identity is incomplete")
	}
	line := transcriptFileLine{EntryID: resultEntryID(conversationID, operationID, generation), Kind: "result",
		ConversationGeneration: generation, OperationID: operationID, InputDigest: inputDigest,
		At: time.Now().UTC(), Result: append(json.RawMessage(nil), result...), SentKeyframe: sentKeyframe,
		HostPromptAppends: append([]seam.HostPromptAppend(nil), appends...), Accepted: append(json.RawMessage(nil), accepted...)}
	return f.appendLine(conversationID, line)
}

// ReadEntry returns the transcript line a reference names.
func (f *TranscriptFiles) ReadEntry(ctx context.Context, conversationID string, ref TranscriptFileRef) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	line, ok := state.byID[ref.EntryID]
	if !ok {
		return nil, fmt.Errorf("conversation transcript entry %s is missing", ref.EntryID)
	}
	if line.Kind == "message" && line.Message != nil {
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
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return Message{}, err
	}
	line, ok := state.byID[ref.EntryID]
	if !ok || line.Kind != "message" || line.Message == nil {
		return Message{}, fmt.Errorf("conversation transcript message entry %s is missing", ref.EntryID)
	}
	m := line.Message
	return Message{
		MessageID: m.MessageID, ConversationID: m.ConversationID, Generation: m.Generation,
		Role: m.Role, OperationID: m.OperationID, Outcome: m.Outcome, CreatedAt: m.CreatedAt,
		Content: append(json.RawMessage(nil), m.Content...), InboxItems: append([]seam.InboxItem(nil), m.InboxItems...),
		AcceptedAt: m.AcceptedAt, WorkingTurns: m.WorkingTurns, Provenance: m.Provenance,
		AgentDefinition: m.AgentDefinition, FinalAssistantReport: m.FinalAssistantReport,
		SentKeyframe: m.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), m.HostPromptAppends...),
	}, nil
}
