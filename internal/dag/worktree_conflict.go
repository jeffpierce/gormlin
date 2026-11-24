package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mergePredecessor struct {
	TaskID    seam.OpaqueID `json:"task_id"`
	AttemptID seam.OpaqueID `json:"attempt_id"`
	Ref       string        `json:"ref"`
	Tip       string        `json:"tip"`
}

type mergeConflictDoc struct {
	ID               string             `json:"id"`
	Base             gitworktree.Base   `json:"base"`
	Predecessors     []mergePredecessor `json:"predecessors"`
	ConflictIndex    int                `json:"conflict_index"`
	Into             string             `json:"into"`
	Tip              string             `json:"tip"`
	Files            []string           `json:"files"`
	NotificationOwed bool               `json:"notification_owed"`
}

type mergeConflictRefusal struct {
	error
	reason string
	record *mergeConflictDoc
}

func (e *mergeConflictRefusal) Unwrap() error { return e.error }

func newMergeConflict(run *runDoc, task *taskDoc, inputs []mergePredecessor, conflict *gitworktree.StartConflictError) (*mergeConflictRefusal, error) {
	// The pair is evidence. A synthetic merge in Into can have a different
	// timestamp on each pass, so only the observed inputs identify the hold.
	raw, err := json.Marshal(struct {
		RunID, TaskID seam.OpaqueID
		Base          gitworktree.Base
		Predecessors  []mergePredecessor
	}{run.RunID, task.ID, *run.WorktreeBase, inputs})
	if err != nil {
		return nil, err
	}
	id := sha256.Sum256(raw)
	reason := conflictHoldText(conflict)
	return &mergeConflictRefusal{
		error:  held(causeDependencyMergeConflict, reason),
		reason: reason,
		record: &mergeConflictDoc{
			ID: hex.EncodeToString(id[:]), Base: *run.WorktreeBase, Predecessors: inputs,
			ConflictIndex: conflict.Index, Into: conflict.Into, Tip: conflict.Tip, Files: conflict.Files, NotificationOwed: true,
		},
	}, nil
}

// retainMergeConflict records evidence and the notification obligation in the
// same write as the hold. It runs before releasing admission ownership. The
// run write checks DAG coordinates without running Git under the write lock.
func (s *Store) retainMergeConflict(ctx context.Context, runID, taskID seam.OpaqueID, conflict *mergeConflictRefusal) error {
	record := conflict.record
	saved := false
	err := s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if r.StopRequested || t == nil || (t.State != "ready" && t.State != "held") || t.Current != "" || len(t.Attempts) > 0 {
			return errNoChange
		}
		if !record.matchesRunInputs(r, t) {
			return held("admission_busy", "The DAG predecessor attempts changed while checking the merge.")
		}
		if t.MergeConflict != nil && t.MergeConflict.ID == record.ID {
			return errNoChange
		}
		t.State, t.Reason, t.MergeConflict = "held", conflict.reason, record
		r.appendLog("task_held", string(taskID), "", t.Reason, "")
		refreshRunState(r)
		r.touch()
		saved = true
		return nil
	})
	if err == nil && saved {
		s.admissionLogger(ctx).Warn("DAG dependency merge conflict recorded", "module", "dag", "receipt", true,
			"run_id", runID, "task_id", taskID, "hold_id", record.ID, "into_commit", record.Into, "predecessor_tip", record.Tip,
			"conflict_index", record.ConflictIndex, "notification_owed", record.NotificationOwed, "objects_pinned", false)
	}
	return err
}

func (c *mergeConflictDoc) matchesRunInputs(r *runDoc, t *taskDoc) bool {
	if r.WorktreeBase == nil || *r.WorktreeBase != c.Base {
		return false
	}
	inputs, _, err := predecessorStartInputs(r, t)
	if err != nil || len(inputs) != len(c.Predecessors) {
		return false
	}
	for i, p := range inputs {
		observed := c.Predecessors[i]
		if p.TaskID != observed.TaskID || p.AttemptID != observed.AttemptID || p.Ref != observed.Ref {
			return false
		}
	}
	return true
}
