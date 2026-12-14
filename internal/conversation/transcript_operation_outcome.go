package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FindOperationOutcome is the outcome on the result line of an operation, in
// the read window of an active conversation whose lines named the operation
// in this process (work_command_index.go). An operation it does not find is
// not known. One with an admission line and no result line that this process
// did not admit was cut off by an earlier process: it is interrupted, as of
// its admission (interrupted_result.go).
func (f *TranscriptFiles) FindOperationOutcome(ctx context.Context, operationID string) (string, time.Time, bool, error) {
	if operationID == "" {
		return "", time.Time{}, false, nil
	}
	for _, id := range workCommandIndexFor(f).names(indexKey{operation: true, id: seam.OpaqueID(operationID)}) {
		if _, err := os.Stat(filepath.Join(f.root, transcriptFileName(id))); err != nil {
			continue // archived or deleted since
		}
		results, _, admissions, err := f.TerminalResults(ctx, id)
		if err != nil {
			return "", time.Time{}, false, err
		}
		if admission, admitted := admissions[operationID]; admitted && !admittedByThisProcess(operationID) && !hasResultFor(results, operationID) {
			slog.Debug("conversation operation outcome read as interrupted", "module", string(seam.ModuleConversation), "conversation_id", id,
				"operation_id", operationID, "cause", "admission_without_result", "admitted_at", admission.At)
			return string(seam.OutcomeInterrupted), admission.At, true, nil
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

func hasResultFor(results []TerminalResultLine, operationID string) bool {
	for _, line := range results {
		if line.OperationID == operationID {
			return true
		}
	}
	return false
}
