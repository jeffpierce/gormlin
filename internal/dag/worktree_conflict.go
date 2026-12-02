package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeConflictPredecessor identifies one exact input to a held merge.
type MergeConflictPredecessor struct {
	TaskID    seam.OpaqueID `json:"task_id"`
	AttemptID seam.OpaqueID `json:"attempt_id"`
	Ref       string        `json:"ref"`
	Tip       string        `json:"tip"`
}

type mergeConflictDoc struct {
	ID                     string                      `json:"id"`
	Base                   gitworktree.Base            `json:"base"`
	Predecessors           []MergeConflictPredecessor  `json:"predecessors"`
	ConflictIndex          int                         `json:"conflict_index"`
	Into                   string                      `json:"into"`
	Tip                    string                      `json:"tip"`
	Files                  []string                    `json:"files"`
	NotificationOwed       bool                        `json:"notification_owed"`
	NotificationSettledTag string                      `json:"notification_settled_tag,omitempty"`
	Prefix                 *gitworktree.ResolvedPrefix `json:"resolved_prefix,omitempty"`
	Resolution             *MergeResolutionReceipt     `json:"resolution,omitempty"`
	// The wait is scoped to this exact resolved hold, not to the run or
	// another task. Preserve its age and alert across service restarts.
	AdmissionWaitSince  string `json:"admission_wait_since,omitempty"`
	AdmissionWaitWedged bool   `json:"admission_wait_wedged,omitempty"`
}

type mergeConflictRefusal struct {
	error
	reason string
	record *mergeConflictDoc
}

func (e *mergeConflictRefusal) Unwrap() error { return e.error }

func newMergeConflict(run *runDoc, task *taskDoc, inputs []MergeConflictPredecessor, conflict *gitworktree.StartConflictError, prefix *gitworktree.ResolvedPrefix) (*mergeConflictRefusal, error) {
	stop, _ := lastStop(run)
	// A subsequent conflict also names the resolution that replaced its
	// earlier prefix. A hold from before Stop cannot name a reopened task.
	raw, err := json.Marshal(struct {
		RunID, TaskID seam.OpaqueID
		Base          gitworktree.Base
		Predecessors  []MergeConflictPredecessor
		Prefix        *gitworktree.ResolvedPrefix `json:",omitempty"`
		StopSequence  int64                       `json:",omitempty"`
		LastRefreshID seam.OpaqueID               `json:",omitempty"`
	}{run.RunID, task.ID, *run.WorktreeBase, inputs, prefix, stop, task.LastMergeRefreshID})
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
			ConflictIndex: conflict.Index, Into: conflict.Into, Tip: conflict.Tip, Files: conflict.Files, NotificationOwed: true, Prefix: prefix,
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
		applyMergeConflict(r, t, conflict)
		refreshRunState(r)
		r.touch()
		saved = true
		return nil
	})
	if err == nil && saved {
		s.logMergeConflict(ctx, runID, taskID, record)
	}
	return err
}

func applyMergeConflict(run *runDoc, task *taskDoc, conflict *mergeConflictRefusal) {
	task.State, task.Reason, task.MergeConflict = "held", conflict.reason, conflict.record
	run.appendLog("task_held", string(task.ID), "", task.Reason, "")
}

func (s *Store) logMergeConflict(ctx context.Context, runID, taskID seam.OpaqueID, record *mergeConflictDoc) {
	s.admissionLogger(ctx).Warn("DAG dependency merge conflict recorded", "module", "dag", "receipt", true,
		"run_id", runID, "task_id", taskID, "hold_id", record.ID, "into_commit", record.Into, "predecessor_tip", record.Tip,
		"conflict_index", record.ConflictIndex, "notification_owed", record.NotificationOwed, "objects_pinned", false)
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
