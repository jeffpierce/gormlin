package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendCopiedMessages writes one canonical batch. Copied entries keep the
// legacy generation/role identity and remain provisional until publication.
func (f *TranscriptFiles) AppendCopiedMessages(ctx context.Context, id string, messages []Message) (refs []TranscriptFileRef, err error) {
	for range maxPinAttempts {
		w, err := f.prepareTranscriptWriter(ctx, id, "append_copied", true)
		if err != nil {
			return nil, err
		}
		refs, err = w.appendCopied(ctx, messages)
		w.close(err)
		if sidecarCause(err) != transcriptIndexSnapshotChanged {
			return refs, err
		}
	}
	return nil, sidecarFailure(transcriptIndexSnapshotChanged, nil)
}

func (w *transcriptIndexWriter) appendCopied(ctx context.Context, messages []Message) ([]TranscriptFileRef, error) {
	tid := w.pin.Metadata().Binding.Identity.TranscriptID
	refs := make([]TranscriptFileRef, len(messages))
	var pending []transcriptFileLine
	queued := make(map[string]transcriptFileLine)
	for i, message := range messages {
		if message.ConversationID != w.id || message.MessageID == "" || (message.Role != "user" && message.Role != "assistant") {
			return nil, errors.New("copied transcript message identity is incomplete")
		}
		entry := TranscriptFileMessage{
			MessageID: message.MessageID, ConversationID: w.id, Generation: message.Generation,
			Role: message.Role, Outcome: message.Outcome, CreatedAt: message.CreatedAt.UTC(),
			Content: append(json.RawMessage(nil), message.Content...), InboxItems: append([]seam.InboxItem(nil), message.InboxItems...),
			AcceptedAt: message.AcceptedAt, WorkingTurns: message.WorkingTurns, Provenance: message.Provenance,
			AgentDefinition: message.AgentDefinition, FinalAssistantReport: message.FinalAssistantReport,
			SentKeyframe: message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), message.HostPromptAppends...),
		}
		line := transcriptFileLine{Version: transcriptFileVersion, EntryID: messageEntryID(w.id, message.Generation, message.Role),
			Kind: "message", ConversationID: w.id, TranscriptID: tid, ConversationGeneration: message.Generation,
			Role: message.Role, At: message.CreatedAt.UTC(), Message: &entry}
		if err := validateTranscriptLine(line, w.id, tid); err != nil {
			return nil, fmt.Errorf("copied transcript message %s: %w", message.MessageID, err)
		}
		prior, exists := queued[line.EntryID]
		if !exists {
			var err error
			prior, exists, err = w.lookup(ctx, line.EntryID)
			if err != nil {
				return nil, err
			}
		}
		if exists {
			if !sameTranscriptLine(prior, line) {
				return nil, fmt.Errorf("copied transcript entry %s conflicts with retained history", line.EntryID)
			}
		} else {
			pending = append(pending, line)
			queued[line.EntryID] = line
		}
		refs[i] = transcriptRef(line)
	}
	if len(pending) > 0 {
		if _, err := w.append(ctx, pending); err != nil {
			return nil, fmt.Errorf("append copied conversation history: %w", err)
		}
	} else {
		unlock := w.files.sidecarStateLock(w.id, w.receipt.Site, &w.receipt.transcriptIndexReadReport)
		defer unlock()
		if err := w.verify(); err != nil {
			return nil, err
		}
	}
	return refs, nil
}
