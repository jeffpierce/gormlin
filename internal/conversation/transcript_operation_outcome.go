package conversation

import (
	"context"
	"encoding/json"
	"time"
)

// Goals ask for the outcome of a specific operation, without a conversation
// ID. Remember where this process saw a result. No command, message, or
// admission is indexed and no transcript is opened to populate the map.
func (f *TranscriptFiles) noteResults(id string, lines []transcriptFileLine) {
	if f.quiet {
		return
	}
	f.mapMu.Lock()
	defer f.mapMu.Unlock()
	for i := range lines {
		line := &lines[i]
		if line.Kind != "result" || line.OperationID == "" {
			continue
		}
		if f.resultChats == nil {
			f.resultChats = make(map[string]string)
		}
		f.resultChats[line.OperationID] = id
	}
}

// FindOperationOutcome reads only the named result from its active window.
// An operation the app has not seen is unknown.
func (f *TranscriptFiles) FindOperationOutcome(ctx context.Context, operationID string) (string, time.Time, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, false, err
	}
	f.mapMu.Lock()
	id := f.resultChats[operationID]
	f.mapMu.Unlock()
	if id == "" {
		return "", time.Time{}, false, nil
	}
	defer f.lockConv(id, "operation_outcome")()
	state, _, _, err := f.state(id)
	if err != nil {
		return "", time.Time{}, false, err
	}
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := &state.ordered[i]
		if line.Kind != "result" || line.OperationID != operationID {
			continue
		}
		var result struct {
			Outcome string `json:"outcome"`
		}
		if err := json.Unmarshal(line.Result, &result); err != nil {
			return "", time.Time{}, false, err
		}
		return result.Outcome, line.At, result.Outcome != "", nil
	}
	return "", time.Time{}, false, nil
}
