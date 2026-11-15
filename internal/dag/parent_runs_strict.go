package dag

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type conversationLiveRun = struct{ Title, State string }

// LiveRunsParentedBy reads all retained run envelopes. Display registry loads
// deliberately skip unreadable files; that is not a safe absence proof for a
// conversation archive or deletion.
func (s *Store) LiveRunsParentedBy(ctx context.Context, conversation seam.OpaqueID) ([]conversationLiveRun, error) {
	if s == nil || conversation == "" {
		return nil, fmt.Errorf("DAG parent conversation is unavailable")
	}
	// The jobs-home snapshot owns its placement/write lock. Do not hold the
	// DAG registry lock while it reads or while the snapshot is decoded.
	jobs, err := s.jobs()
	if err != nil {
		return nil, err
	}
	retained, err := jobs.ListRetainedStrict(kindDAG)
	if err != nil {
		return nil, fmt.Errorf("read retained Jobs runs: %w", err)
	}
	out := []conversationLiveRun{}
	for _, job := range retained {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var run runDoc
		if err := json.Unmarshal(job.Body, &run); err != nil {
			return nil, fmt.Errorf("decode retained Jobs run %s: %w", job.ID, err)
		}
		parent := run.Parent
		if string(run.RunID) != job.ID || parent.ConversationID == "" || parent.StandingAgentID == "" || parent.HeadID == "" || parent.Generation < 0 ||
			string(parent.ConversationID) != job.Owner.ConversationID || string(parent.StandingAgentID) != job.Owner.StandingAgentID {
			return nil, fmt.Errorf("retained Jobs run %s has inconsistent run or parent identity", job.ID)
		}
		switch run.State {
		case "pending", "running", "held", "completed", "failed", "cancelled", "interrupted":
		default:
			return nil, fmt.Errorf("retained Jobs run %s has unknown state %q", job.ID, run.State)
		}
		if envelopeState(&run) != job.State {
			return nil, fmt.Errorf("retained Jobs run %s state %q conflicts with job state %q", job.ID, run.State, job.State)
		}
		if parent.ConversationID == conversation && !terminalGoalDAGRun(run.State) {
			out = append(out, conversationLiveRun{Title: run.Title, State: run.State})
		}
	}
	return out, nil
}
