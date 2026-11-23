package conversation

import (
	"context"
	"errors"
	"fmt"
)

// readTranscriptRef finds the line of a message (record_kind "message", by
// message id) or terminal result (record_kind "result", by operation id) in
// the conversation's transcript file. The file is the index. It reads the
// transcripts of f, the files its caller holds, not the process's most
// recently opened folder.
func (f *TranscriptFiles) readTranscriptRef(_ context.Context, conversationID, kind, recordID string) (TranscriptFileRef, error) {
	if f == nil {
		return TranscriptFileRef{}, errors.New("read transcript file reference: transcript files are not open")
	}
	defer f.lockConv(conversationID, "read_ref")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: %w", err)
	}
	projection := state.committedOf(conversationID)
	if projection.err != nil {
		return TranscriptFileRef{}, projection.err
	}
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := state.ordered[i]
		switch {
		case kind == "message" && line.Kind == "message" && line.Message != nil && line.Message.MessageID == recordID && projection.p.entries[line.EntryID],
			kind == "result" && line.Kind == "result" && line.OperationID == recordID:
			return transcriptRef(line), nil
		}
	}
	return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: no %s line %q in conversation %s", kind, recordID, conversationID)
}
