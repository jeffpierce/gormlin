package conversation

import (
	"context"
	"encoding/json"
	"fmt"
)

// Fact names the plan feature writes into a conversation's own transcript
// file: a plan proposal and its decision, and the tier to return to when a plan
// is approved. Older transcripts still hold "todo" fact lines; they stay on
// disk untouched and nothing reads or writes them any more.
const (
	FactPlan       = "plan"
	FactPlanReturn = "plan_return"
)

func operatorFactName(name string) error {
	switch name {
	case FactPlan, FactPlanReturn:
		return nil
	}
	return fmt.Errorf("transcript fact %q is not one of plan or plan_return", name)
}

// AppendOperatorFact appends one plan fact line to the conversation's
// transcript. It is durable when it returns.
func AppendOperatorFact(ctx context.Context, conversationID, name string, value any) error {
	if err := operatorFactName(name); err != nil {
		return err
	}
	files, err := settledFiles()
	if err != nil {
		return err
	}
	return files.AppendFact(ctx, conversationID, name, value)
}

// ConfirmOperatorFacts reconciles visibility with durability before resuming a
// previously accepted plan. Callers re-read its snapshot after confirmation.
func ConfirmOperatorFacts(ctx context.Context, conversationID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	files, err := settledFiles()
	if err != nil {
		return err
	}
	defer files.lockConv(conversationID, "confirm_operator_facts")()
	path, id, err := files.path(conversationID)
	if err != nil {
		return err
	}
	files.dropOpen(conversationID)
	state, err := readTranscriptFile(path, conversationID, id, true)
	if err != nil {
		return err
	}
	if err := syncTranscript(path); err != nil {
		return err
	}
	files.clearUncertain(conversationID)
	files.putOpen(conversationID, state)
	return nil
}

// ReadOperatorFacts returns at most limit of the newest lines of one plan/todo
// fact, oldest first. more reports that older lines exist beyond the limit.
func ReadOperatorFacts(ctx context.Context, conversationID, name string, limit int) (lines []json.RawMessage, more bool, err error) {
	if err := operatorFactName(name); err != nil {
		return nil, false, err
	}
	if limit < 1 {
		return nil, false, fmt.Errorf("transcript fact read limit must be at least 1, got %d", limit)
	}
	files, err := settledFiles()
	if err != nil {
		return nil, false, err
	}
	return files.factLines(ctx, conversationID, name, limit)
}

func (f *TranscriptFiles) factLines(ctx context.Context, conversationID, name string, limit int) ([]json.RawMessage, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	defer f.lockConv(conversationID, "fact_lines")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, false, err
	}
	var out []json.RawMessage
	more := false
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := state.ordered[i]
		if line.Kind != factKinds || line.Fact != name {
			continue
		}
		if len(out) == limit {
			more = true
			break
		}
		out = append(out, append(json.RawMessage(nil), line.Value...))
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, more, nil
}
