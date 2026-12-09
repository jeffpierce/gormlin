package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FindOperationOutcome uses terminal result lines only, of active
// conversations. It parses the transcripts the transcript index names for the
// operation (work_command_index.go) and, of those the index could not read,
// the ones whose bytes contain the id; it used to parse every conversation in
// full and keep each one open (1.1 GB of heap on a long-used profile).
func (f *TranscriptFiles) FindOperationOutcome(ctx context.Context, operationID string) (string, time.Time, bool, error) {
	if operationID == "" {
		return "", time.Time{}, false, nil
	}
	ids, err := f.operationTranscripts(ctx, operationID)
	if err != nil {
		return "", time.Time{}, false, err
	}
	type selected struct {
		conversation string
		entryID      string
		ordinal      int
		outcome      string
		at           time.Time
	}
	var chosen *selected
	var candidates, resultCandidates int
	var bodyBytes int64
	for _, id := range ids {
		var current *selected
		err := readTranscriptEvidence(ctx, f, id, "operation_outcome", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
			return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operationID, NewestFirst: true}, func(loc transcriptIndexLocator) (bool, error) {
				candidates++
				if loc.Kind != "result" {
					return true, nil
				}
				resultCandidates++
				if current != nil {
					return true, nil
				}
				var outcome string
				raw, err := indexedWorkField(ctx, read, loc, []string{"result", "outcome"}, 64<<10)
				if err != nil {
					return false, err
				}
				bodyBytes += int64(len(raw))
				if err := json.Unmarshal(raw, &outcome); err != nil {
					return false, err
				}
				current = &selected{conversation: id, entryID: loc.EntryID, ordinal: loc.Ordinal, outcome: outcome, at: loc.At}
				return true, nil
			})
		})
		if err != nil {
			slog.WarnContext(ctx, "work operation lookup refused", "module", string(seam.ModuleConversation), "operation_id", operationID,
				"conversation_id", id, "candidate_count", candidates, "selected_entry_id", "", "cause", sidecarCause(err))
			return "", time.Time{}, false, err
		}
		if current != nil {
			if chosen != nil {
				err := &transcriptIndexError{Cause: transcriptIndexCause("operation_outcome_duplicate"), Err: fmt.Errorf("operation appears in terminal results in multiple conversations")}
				slog.WarnContext(ctx, "work operation lookup refused", "module", string(seam.ModuleConversation), "operation_id", operationID,
					"candidate_count", candidates, "result_candidate_count", resultCandidates,
					"selected_conversation_id", chosen.conversation, "selected_entry_id", chosen.entryID,
					"selected_ordinal", chosen.ordinal, "cause", sidecarCause(err))
				return "", time.Time{}, false, err
			}
			chosen = current
		}
	}
	if chosen == nil || chosen.outcome == "" {
		selectedConversation, selectedEntry := "", ""
		selectedOrdinal := 0
		if chosen != nil {
			selectedConversation, selectedEntry, selectedOrdinal = chosen.conversation, chosen.entryID, chosen.ordinal
		}
		slog.DebugContext(ctx, "work operation lookup", "module", string(seam.ModuleConversation), "operation_id", operationID,
			"candidate_count", candidates, "result_candidate_count", resultCandidates, "selected_conversation_id", selectedConversation,
			"selected_entry_id", selectedEntry, "selected_ordinal", selectedOrdinal,
			"transcript_bytes_decoded", bodyBytes, "outcome", "unknown")
		return "", time.Time{}, false, nil
	}
	slog.DebugContext(ctx, "work operation lookup", "module", string(seam.ModuleConversation), "operation_id", operationID,
		"candidate_count", candidates, "result_candidate_count", resultCandidates, "selected_conversation_id", chosen.conversation, "selected_entry_id", chosen.entryID,
		"selected_ordinal", chosen.ordinal, "transcript_bytes_decoded", bodyBytes, "outcome", "qualified")
	return chosen.outcome, chosen.at, true, nil
}

// operationTranscripts lists the active conversations that can hold a result
// line of operationID, in id order: every one when the index was not built.
func (f *TranscriptFiles) operationTranscripts(ctx context.Context, operationID string) ([]string, error) {
	look, err := workCommandIndexFor(f).lookup(ctx, f, indexKey{operation: true, id: seam.OpaqueID(operationID)})
	if err != nil {
		return nil, err
	}
	if look.unusable != nil {
		return nil, fmt.Errorf("work replay: operation index unavailable: %w", look.unusable)
	}
	var ids []string
	for _, id := range look.conversations {
		if _, statErr := os.Stat(filepath.Join(f.root, transcriptFileName(id))); statErr == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
