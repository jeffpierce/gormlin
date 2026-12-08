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
	for _, id := range ids {
		var outcome string
		var at time.Time
		found := false
		var bodyBytes int64
		var candidates int
		err := readTranscriptEvidence(ctx, f, id, "operation_outcome", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
			return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operationID}, func(loc transcriptIndexLocator) (bool, error) {
				candidates++
				if loc.Kind != "result" {
					return true, nil
				}
				if found {
					return false, fmt.Errorf("work replay: duplicate terminal result for operation")
				}
				raw, err := indexedWorkField(ctx, read, loc, []string{"result", "outcome"}, 64<<10)
				if err != nil {
					return false, err
				}
				bodyBytes += int64(len(raw))
				if err := json.Unmarshal(raw, &outcome); err != nil {
					return false, err
				}
				at, found = loc.At, true
				return true, nil
			})
		})
		if err != nil {
			return "", time.Time{}, false, err
		}
		slog.DebugContext(ctx, "work operation lookup", "module", string(seam.ModuleConversation), "operation_id", operationID,
			"conversation_id", id, "candidate_count", candidates, "transcript_bytes_decoded", bodyBytes, "outcome", "qualified")
		if found && outcome != "" {
			return outcome, at, true, nil
		}
	}
	return "", time.Time{}, false, nil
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
