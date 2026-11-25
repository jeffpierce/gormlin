package dag

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

// A host that composed no goal owner must not refuse to create a run: the run
// starts unattributed and the log says why.
func TestRecordRunGoalWithoutGoalOwnerStartsUnattributedAndLogs(t *testing.T) {
	var buf bytes.Buffer
	s := &Store{log: slog.New(slog.NewJSONHandler(&buf, nil))}
	run := &runDoc{RunID: "run-1", CallerOperationID: "op-1"}
	if err := s.recordRunGoal(context.Background(), run); err != nil {
		t.Fatalf("a missing goal owner refused the run: %v", err)
	}
	if run.GoalID != "" {
		t.Fatalf("run attributed to %q without a goal owner", run.GoalID)
	}
	for _, want := range []string{"goal_execution_reader_missing", "run-1", "op-1"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("log lacks %q: %s", want, buf.String())
		}
	}
}
