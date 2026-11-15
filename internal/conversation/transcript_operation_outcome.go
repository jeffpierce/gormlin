package conversation

import (
	"context"
	"encoding/json"
	"time"
)

// FindOperationOutcome uses terminal result lines only. The shared file owner
// reconciles any process-local Sync uncertainty before exposing their outcome.
func (f *TranscriptFiles) FindOperationOutcome(ctx context.Context, operationID string) (string, time.Time, bool, error) {
	if operationID == "" {
		return "", time.Time{}, false, nil
	}
	ids, err := f.ConversationIDs(ctx)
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
