package conversation

import (
	"context"
	"encoding/json"
	"sort"
)

func (f *TranscriptFiles) FindResult(ctx context.Context, conversationID, operationID string, generation int64) (json.RawMessage, bool, error) {
	if transcriptEvidenceIndexReady {
		return findIndexedResult(ctx, f, conversationID, operationID, generation)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	defer f.lockConv(conversationID, "find_result")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, false, err
	}
	line, ok := state.byID[resultEntryID(conversationID, operationID, generation)]
	if !ok {
		return nil, false, nil
	}
	return append(json.RawMessage(nil), line.Result...), true, nil
}

func findIndexedResult(ctx context.Context, reader transcriptIndexReader, conversationID, operationID string, generation int64) (json.RawMessage, bool, error) {
	var body json.RawMessage
	var found bool
	err := readTranscriptEvidence(ctx, reader, conversationID, "find_result", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		loc, ok, err := read.locate(ctx, resultEntryID(conversationID, operationID, generation))
		if err != nil {
			return err
		}
		if !ok {
			read.receipt.Outcome = "absent"
			return nil
		}
		if loc.Kind != "result" || loc.OperationID != operationID || loc.Generation != generation {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
		}
		line, err := read.line(ctx, loc)
		if err == nil {
			body, found = line.Result, true
			read.receipt.Outcome = "found"
		}
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return body, found, nil
}

// Lines returns a stable ordered view for standalone inspection.
func (f *TranscriptFiles) Lines(ctx context.Context, conversationID string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "lines")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	lines := append([]transcriptFileLine(nil), state.ordered...)
	sortTranscriptLines(lines)
	out := make([]json.RawMessage, len(lines))
	for i, line := range lines {
		out[i], err = json.Marshal(line)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func sortTranscriptLines(lines []transcriptFileLine) {
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].ConversationGeneration != lines[j].ConversationGeneration {
			return lines[i].ConversationGeneration < lines[j].ConversationGeneration
		}
		if lines[i].Kind != lines[j].Kind {
			return lines[i].Kind < lines[j].Kind
		}
		return lines[i].EntryID < lines[j].EntryID
	})
}
