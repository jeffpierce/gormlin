package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// writeTranscriptRefTx is retired: a line in the transcript file is its own
// reference. It only validates the reference it is handed.
func writeTranscriptRefTx(_ context.Context, _ *ledger.WriteTx, conversationID, kind, recordID string, generation int64, ref TranscriptFileRef) error {
	if conversationID == "" || kind == "" || recordID == "" || generation < 0 || ref.TranscriptID == "" || ref.EntryID == "" || ref.Digest == "" {
		return errors.New("incomplete transcript file reference")
	}
	return nil
}

// readTranscriptRef finds the line of a message (record_kind "message", by
// message id) or terminal result (record_kind "result", by operation id) in
// the conversation's transcript file. The reader argument is unused: the file
// is the index.
func readTranscriptRef(_ context.Context, _ any, conversationID, kind, recordID string) (TranscriptFileRef, error) {
	files := defaultTranscriptFiles()
	if files == nil {
		return TranscriptFileRef{}, errors.New("read transcript file reference: transcript files are not open")
	}
	files.mu.Lock()
	defer files.mu.Unlock()
	state, _, _, err := files.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: %w", err)
	}
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := state.ordered[i]
		switch {
		case kind == "message" && line.Kind == "message" && line.Message != nil && line.Message.MessageID == recordID,
			kind == "result" && line.Kind == "result" && line.OperationID == recordID:
			return transcriptRef(line), nil
		}
	}
	return TranscriptFileRef{}, fmt.Errorf("read transcript file reference: no %s line %q in conversation %s", kind, recordID, conversationID)
}

// requireFileRefManagerWhenReferenced is retired with the reference table.
func requireFileRefManagerWhenReferenced(_ context.Context, _ any, _, _, _ string, _ *TranscriptFiles) error {
	return nil
}
