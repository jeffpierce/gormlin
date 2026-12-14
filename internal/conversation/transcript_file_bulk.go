package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendCopiedMessages writes a new conversation's copied history (Branch)
// with one open, one write and one Sync for the whole set, instead of a
// synced append per message. Each line is keyed like AppendMessage
// (conversation/generation/role) and is not compared with the lines already in
// the file: a retry writes the lines again. Like appendLineHeld it does not
// read the file first; a read window the cache holds gets the lines too.
// The messages carry no operation: they were committed by the source
// conversation, not by a turn of this one.
func (f *TranscriptFiles) AppendCopiedMessages(ctx context.Context, conversationID string, messages []Message) ([]TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "append_copied")()
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return nil, err
	}
	refs := make([]TranscriptFileRef, len(messages))
	pending := make([]transcriptFileLine, 0, len(messages))
	sizes := make([]int64, 0, len(messages))
	var body []byte
	for _, message := range messages {
		entry := TranscriptFileMessage{
			MessageID: message.MessageID, ConversationID: conversationID, Generation: message.Generation,
			Role: message.Role, Outcome: message.Outcome, CreatedAt: message.CreatedAt.UTC(),
			Content: append(json.RawMessage(nil), message.Content...), InboxItems: append([]seam.InboxItem(nil), message.InboxItems...),
			AcceptedAt: message.AcceptedAt, WorkingTurns: message.WorkingTurns, Provenance: message.Provenance,
			AgentDefinition: message.AgentDefinition, FinalAssistantReport: message.FinalAssistantReport,
			SentKeyframe: message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), message.HostPromptAppends...),
		}
		line := transcriptFileLine{Version: transcriptFileVersion, EntryID: messageEntryID(conversationID, message.Generation, message.Role),
			Kind: "message", ConversationID: conversationID, TranscriptID: transcriptID, ConversationGeneration: message.Generation,
			Role: message.Role, At: message.CreatedAt.UTC(), Message: &entry}
		data, err := json.Marshal(line)
		if err != nil {
			return nil, fmt.Errorf("encode copied transcript entry: %w", err)
		}
		var retained transcriptFileLine
		if err := json.Unmarshal(data, &retained); err != nil {
			return nil, err
		}
		body = append(append(body, data...), '\n')
		sizes = append(sizes, int64(len(data))+1)
		pending = append(pending, retained)
	}
	if len(pending) == 0 {
		return refs, nil
	}
	if err := repairTornTranscriptTail(path); err != nil {
		return nil, err
	}
	state := f.openState(conversationID)
	at, err := f.writeTranscriptBytes(conversationID, path, pending[0].EntryID, body)
	if err != nil {
		if state != nil {
			state.tailUncertain = true
		}
		return nil, fmt.Errorf("append copied conversation history: %w", err)
	}
	for n, line := range pending {
		if at >= 0 {
			line.offset = at
			at += sizes[n]
		}
		if state != nil {
			state.byID[line.EntryID] = line
			state.ordered = append(state.ordered, line)
		}
		refs[n] = transcriptRef(line)
	}
	if state != nil {
		f.noteAppendedLocked(conversationID, path, state)
	}
	return refs, nil
}
