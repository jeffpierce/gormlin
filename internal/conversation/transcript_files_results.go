package conversation

import (
	"context"
	"encoding/json"
	"time"
)

// TerminalResultLine is one terminal "result" line of a transcript file.
type TerminalResultLine struct {
	EntryID     string
	OperationID string
	Result      json.RawMessage
	At          time.Time
}

// TerminalResults returns the terminal result lines of a conversation, oldest
// first, the operation ids of its committed messages, and its admission lines
// by operation id.
func (f *TranscriptFiles) TerminalResults(ctx context.Context, conversationID string) ([]TerminalResultLine, map[string]bool, map[string]AdmissionLine, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	return readTerminalResults(ctx, f, conversationID)
}

func readTerminalResults(ctx context.Context, reader transcriptIndexReader, conversationID string) ([]TerminalResultLine, map[string]bool, map[string]AdmissionLine, error) {
	var results []TerminalResultLine
	committed := map[string]bool{}
	admissions := map[string]AdmissionLine{}
	err := readTranscriptEvidence(ctx, reader, conversationID, "terminal_results", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		resultRefs, err := read.ordered(ctx, transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "result"})
		if err != nil {
			return err
		}
		admissionRefs, err := read.ordered(ctx, transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "admission"})
		if err != nil {
			return err
		}
		messageRefs, err := read.ordered(ctx, transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "message"})
		if err != nil {
			return err
		}
		cut := read.pin.Metadata()
		var committedRoot committedIndexRoot
		if err := readCommittedPage(ctx, read.pin, "", &committedRoot, true, &read.receipt.transcriptIndexReadReport); err != nil {
			return err
		}
		if err := committedRoot.refusal(); err != nil {
			return err
		}
		for _, loc := range resultRefs {
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			if line.Kind != "result" || line.EntryID != loc.EntryID || line.OperationID != loc.OperationID {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			results = append(results, TerminalResultLine{EntryID: line.EntryID, OperationID: line.OperationID,
				Result: append(json.RawMessage(nil), line.Result...), At: line.At})
		}
		for _, loc := range admissionRefs {
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			if line.Kind != "admission" || line.EntryID != loc.EntryID || line.OperationID != loc.OperationID {
				return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			admissions[line.OperationID] = admissionEvidence(line)
		}
		for _, loc := range messageRefs {
			if loc.OperationID == "" {
				continue
			}
			if loc.Binding != cut.Binding {
				return sidecarFailure(transcriptIndexSnapshotChanged, nil)
			}
			var publication int
			if err := readCommittedPage(ctx, read.pin, "member/"+loc.EntryID, &publication, false, &read.receipt.transcriptIndexReadReport); err != nil {
				return err
			}
			if publication != 0 && (publication <= loc.Ordinal || publication > loc.Binding.LastOrdinal) {
				return badCommittedPage("membership")
			}
			if publication != 0 {
				committed[loc.OperationID] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return results, committed, admissions, nil
}
