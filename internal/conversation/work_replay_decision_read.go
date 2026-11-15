package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readWorkDecisionFact(ctx context.Context, file *os.File, span replayJSONSpan, conversation, entry string, command seam.OpaqueID) (*workReplayDecision, bool, error) {
	fields, err := replayFields(ctx, file, span, "version", "producer", "decision")
	if err != nil {
		return nil, false, err
	}
	decision, err := replayFields(ctx, file, fields["decision"], "command")
	if err != nil {
		return nil, false, err
	}
	request, err := replayFields(ctx, file, decision["command"], "command_id")
	if err != nil {
		return nil, false, err
	}
	var saved seam.OpaqueID
	if err = replayField(file, request["command_id"], &saved, 64<<10); err != nil || saved == "" {
		return nil, false, fmt.Errorf("work replay: decision command identity is unreadable: %v", err)
	}
	if saved != command {
		return nil, false, nil
	}
	var raw json.RawMessage
	if err = replayField(file, span, &raw, maxReplayDecisionBytes); err != nil {
		return nil, false, err
	}
	var value workReplayDecision
	if err = json.Unmarshal(raw, &value); err != nil {
		return nil, false, err
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, false, fmt.Errorf("work replay: retained decision is not its exact canonical payload")
	}
	if entry != workDecisionEntryID(conversation, command) {
		return nil, false, fmt.Errorf("work replay: decision entry identity differs")
	}
	if err = validateWorkReplayDecision(conversation, value); err != nil {
		return nil, false, err
	}
	return &value, true, nil
}
