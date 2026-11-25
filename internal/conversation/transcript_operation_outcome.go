package conversation

import (
	"context"
	"encoding/json"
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
		results, _, _, err := f.TerminalResults(ctx, id)
		if err != nil {
			return "", time.Time{}, false, err
		}
		for _, line := range results {
			if line.OperationID != operationID {
				continue
			}
			var result struct {
				Outcome string `json:"outcome"`
			}
			if err := json.Unmarshal(line.Result, &result); err != nil {
				return "", time.Time{}, false, err
			}
			if result.Outcome != "" {
				return result.Outcome, line.At, true, nil
			}
		}
	}
	return "", time.Time{}, false, nil
}

// operationTranscripts lists the active conversations that can hold a result
// line of operationID, in id order: every one when the index was not built.
func (f *TranscriptFiles) operationTranscripts(ctx context.Context, operationID string) ([]string, error) {
	look, err := workCommandIndexFor(f).lookup(ctx, indexKey{operation: true, id: seam.OpaqueID(operationID)})
	if err != nil {
		return nil, err
	}
	if look.unusable != nil {
		return f.ConversationIDs(ctx)
	}
	var ids []string
	for _, id := range look.conversations {
		if _, statErr := os.Stat(filepath.Join(f.root, transcriptFileName(id))); statErr == nil {
			ids = append(ids, id)
		}
	}
	for _, id := range look.unread {
		path := filepath.Join(f.root, transcriptFileName(id))
		if _, statErr := os.Stat(path); statErr == nil && !slices.Contains(ids, id) && transcriptMentions(path, operationID) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
