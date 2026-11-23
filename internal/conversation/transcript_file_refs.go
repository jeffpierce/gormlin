package conversation

import (
	"context"
	"errors"
	"fmt"
)

// readTranscriptRef finds the line of a message (record_kind "message", by
// message id) or terminal result (record_kind "result", by operation id) in
// the conversation's transcript file. The file is the index.
func readTranscriptRef(_ context.Context, conversationID, kind, recordID string) (TranscriptFileRef, error) {
	files := defaultTranscriptFiles()
	if files == nil {
		return TranscriptFileRef{}, errors.New("read transcript file reference: transcript files are not open")
	}
	defer files.lockConv(conversationID, "read_ref")()
	state, _, _, err := files.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: %w", err)
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := state.ordered[i]
		switch {
		case kind == "message" && line.Kind == "message" && line.Message != nil && line.Message.MessageID == recordID && projection.entries[line.EntryID],
			kind == "result" && line.Kind == "result" && line.OperationID == recordID:
			return transcriptRef(line), nil
		}
	}
	return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: no %s line %q in conversation %s", kind, recordID, conversationID)
}
