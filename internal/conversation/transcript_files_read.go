package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (f *TranscriptFiles) FindResult(ctx context.Context, conversationID, operationID string, generation int64) (json.RawMessage, bool, error) {
	var body json.RawMessage
	var selected string
	var committedRef string
	var outcome string
	err := readTranscriptEvidence(ctx, f, conversationID, "find_result", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		loc, committed, assistant, resultOutcome, err := selectCommittedResult(ctx, read, conversationID, operationID, generation)
		selected, committedRef, outcome = loc.EntryID, assistant, resultOutcome
		if err != nil {
			return err
		}
		if !committed {
			read.receipt.Outcome = outcome
			return nil
		}
		line, err := read.line(ctx, loc)
		if err != nil {
			return err
		}
		body = append(json.RawMessage(nil), line.Result...)
		read.receipt.Outcome = "found"
		return nil
	})
	slog.DebugContext(ctx, "conversation transcript result selector", "module", string(seam.ModuleConversation),
		"caller", "find_result", "conversation_id", conversationID, "operation_id", operationID,
		"generation", generation, "selected_ref", selected, "committed_ref", committedRef, "outcome", outcome,
		"typed_refusal", transcriptReadCause(err))
	if err != nil {
		return nil, false, err
	}
	return body, outcome == "committed", nil
}

func readIndexedWorkResultBody(ctx context.Context, reader transcriptIndexReader, conversationID, operationID string, generation int64) (json.RawMessage, error) {
	var body json.RawMessage
	var foundResult bool
	err := readTranscriptEvidence(ctx, reader, conversationID, "work_replay_full_result", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		loc, found, err := read.locate(ctx, resultEntryID(conversationID, operationID, generation))
		if err != nil {
			return err
		}
		if !found {
			read.receipt.Outcome = "absent"
			return nil
		}
		if loc.Kind != "result" || loc.OperationID != operationID || loc.Generation != generation {
			return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("retained terminal result locator identity differs")}
		}
		line, err := read.line(ctx, loc)
		if err != nil {
			return err
		}
		body = append(json.RawMessage(nil), line.Result...)
		foundResult = true
		read.receipt.Outcome = "found"
		return nil
	})
	if err == nil && !foundResult {
		err = &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("retained terminal result is absent")}
	}
	return body, err
}

// selectCommittedResult proves that a result belongs to the committed index
// cut. Callers read the selected line themselves so their pin can enforce its
// own materialization policy.
func selectCommittedResult(ctx context.Context, read *transcriptEvidenceRead, conversationID, operationID string, generation int64) (transcriptIndexLocator, bool, string, string, error) {
	loc, found, err := read.locate(ctx, resultEntryID(conversationID, operationID, generation))
	if err != nil {
		return transcriptIndexLocator{}, false, "", "", err
	}
	if !found {
		return transcriptIndexLocator{}, false, "", "absent", nil
	}
	if loc.Kind != "result" || loc.OperationID != operationID || loc.Generation != generation {
		return loc, false, "", "", &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	var root committedIndexRoot
	var stats transcriptIndexReadReport
	if err := readCommittedPage(ctx, read.pin, "", &root, true, &stats); err != nil {
		read.add(stats)
		return loc, false, "", "", err
	}
	read.add(stats)
	if err := root.refusal(); err != nil {
		return loc, false, "", "", err
	}
	var pair committedIndexPair
	stats = transcriptIndexReadReport{}
	if err := readCommittedPage(ctx, read.pin, committedPairKey(generation), &pair, false, &stats); err != nil {
		read.add(stats)
		return loc, false, "", "", err
	}
	read.add(stats)
	if pair.Assistant == "" && pair.Head.HeadID == "" {
		return loc, false, "", "provisional", nil
	}
	if pair.Head.Generation != generation || pair.Publication != loc.Ordinal || pair.Assistant == "" {
		return loc, false, "", "", &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	assistant, found, err := read.locate(ctx, pair.Assistant)
	if err != nil {
		return loc, false, pair.Assistant, "", err
	}
	if !found || assistant.Kind != "message" || assistant.Role != "assistant" || assistant.Generation != generation {
		return loc, false, pair.Assistant, "", &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	publication, stats, err := transcriptIndexCommittedMembership(ctx, read.pin, assistant)
	read.add(stats)
	if err != nil {
		return loc, false, pair.Assistant, "", err
	}
	if publication == 0 {
		return loc, false, pair.Assistant, "provisional", nil
	}
	if publication != loc.Ordinal {
		return loc, false, pair.Assistant, "", &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	return loc, true, pair.Assistant, "committed", nil
}

// Lines is an explicit inspection API. It reads every indexed canonical line
// at one tolerant cut, while checking message publication against that same cut.
func (f *TranscriptFiles) Lines(ctx context.Context, conversationID string) ([]json.RawMessage, error) {
	var indexed *transcriptEvidenceRead
	var lines []transcriptFileLine
	var committedMessages, provisionalMessages int
	err := readTranscriptEvidence(ctx, f, conversationID, "lines", transcriptIndexTolerant, func(read *transcriptEvidenceRead) error {
		indexed = read
		return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexAll}, func(loc transcriptIndexLocator) (bool, error) {
			if loc.Kind == "message" {
				publication, stats, err := transcriptIndexCommittedMembership(ctx, read.pin, loc)
				read.add(stats)
				if err != nil {
					return false, err
				}
				if publication == 0 {
					provisionalMessages++
				} else {
					committedMessages++
				}
			}
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, err
			}
			lines = append(lines, line)
			return true, nil
		})
	})
	if indexed != nil {
		r := indexed.receipt
		slog.DebugContext(ctx, "conversation transcript lines selected", "module", string(seam.ModuleConversation),
			"caller", "lines", "conversation_id", conversationID, "transcript_id", r.TranscriptID,
			"captured_eof", r.CapturedEOF, "prefix_bytes", r.PrefixBytes, "selected_refs", len(lines),
			"committed_message_refs", committedMessages, "provisional_message_refs", provisionalMessages,
			"transcript_bytes_read", r.TranscriptBytesRead, "transcript_bytes_decoded", r.TranscriptBytesDecoded,
			"typed_refusal", transcriptReadCause(err))
	}
	if err != nil {
		return nil, err
	}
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

func transcriptReadCause(err error) string {
	var indexed *transcriptIndexError
	if errors.As(err, &indexed) {
		return string(indexed.Cause)
	}
	return ""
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
