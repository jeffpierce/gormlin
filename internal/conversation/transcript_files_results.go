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
	defer f.lockConv(conversationID, "terminal_results")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, nil, nil, err
	}
	projection := state.committedOf(conversationID)
	if projection.err != nil {
		return nil, nil, nil, projection.err
	}
	var results []TerminalResultLine
	committed := map[string]bool{}
	admissions := map[string]AdmissionLine{}
	for _, line := range state.ordered {
		switch {
		case line.Kind == "result":
			results = append(results, TerminalResultLine{EntryID: line.EntryID, OperationID: line.OperationID,
				Result: append(json.RawMessage(nil), line.Result...), At: line.At})
		case line.Kind == "admission":
			admissions[line.OperationID] = AdmissionLine{EntryID: line.EntryID, OperationID: line.OperationID,
				Generation: line.ConversationGeneration, Accepted: append(json.RawMessage(nil), line.Accepted...), At: line.At}
			if line.Origin != nil {
				admission := admissions[line.OperationID]
				admission.Origin = *line.Origin
				admissions[line.OperationID] = admission
			}
		case line.Kind == "message" && line.Message != nil && line.Message.OperationID != "" && projection.p.entries[line.EntryID]:
			committed[line.Message.OperationID] = true
		}
	}
	return results, committed, admissions, nil
}
