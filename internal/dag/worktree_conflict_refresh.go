package dag

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errMergeSuperseded = errors.New("DAG merge hold superseded before admission")

func (s *Store) verifyResolvedAdmissionInputs(ctx context.Context, run *runDoc, task *taskDoc, wt *worktreeDoc, action *preparedAdmissionAction) error {
	err := s.validateMergeInputs(ctx, run, task)
	if err == nil {
		return nil
	}
	if cleanupErr := s.discardWorktree(ctx, run, wt, err); cleanupErr != nil {
		return errors.Join(cleanupErr, err)
	}
	action.handoffComplete() // The unreserved worktree was observably discarded.
	if !replaceableMergeInputs(err) {
		return err
	}
	return s.supersedeForAdmission(ctx, run, task, err)
}

// supersedeForAdmission folds fresh inputs for a hold whose saved inputs went stale during admission.
// errMergeSuperseded promises that a replacement (or a cleared hold) was written, which is what makes
// Advance skip the task and wait for the next pass. When the ref moved back so the fresh inputs equal the
// hold's own, nothing is written: the pass would skip a task that stays ready with no wake to re-admit it.
// That case is refused with its own cause so the run holds, retries at backoff and names why.
func (s *Store) supersedeForAdmission(ctx context.Context, run *runDoc, task *taskDoc, cause error) error {
	receipt, err := s.supersedeMergeConflict(ctx, run, task, "", cause, nil)
	if err != nil {
		return err
	}
	if receipt.Outcome == "inputs_current" {
		// The task's own status says it is waiting, with this hold and cause, not ready.
		elapsed, wedged, waitErr := s.recordMergeAdmissionWait(ctx, run.RunID, task.ID, receipt.HoldID)
		log := s.admissionLogger(ctx).With("module", "dag", "receipt", true,
			"run_id", run.RunID, "task_id", task.ID, "hold_id", receipt.HoldID, "input_cause", mergeResolutionCause(cause),
			"cause", causeMergeInputsRecurred)
		attrs := []any{"wait_recorded", waitErr == nil,
			"effect", "no replacement was written; this task was not admitted and the run is held, retried at backoff"}
		if waitErr == nil {
			attrs = append(attrs, "task_shown_as", "pending")
		} else {
			attrs = append(attrs, "wait_cause", mergeResolutionCause(waitErr))
		}
		log.Warn("DAG admission found the merge inputs current again", attrs...)
		if wedged {
			log.Error("DAG task admission wedged: not advanced past its bound",
				"outage_ms", elapsed.Milliseconds(), "bound_ms", mergeAdmissionWedgeAfter.Milliseconds(),
				"broken", "this task still cannot start; admission retries continue")
		}
		return errors.Join(held(causeMergeInputsRecurred, "A predecessor ref moved during admission and moved back; no replacement merge hold was written, so admission is retried."), waitErr)
	}
	return errMergeSuperseded
}

type MergeConflictRefreshReceipt struct {
	MergeConflictKey
	ID      seam.OpaqueID          `json:"id"`
	Outcome string                 `json:"outcome"`
	Start   string                 `json:"start_commit,omitempty"`
	Next    *MergeConflictSnapshot `json:"next_conflict,omitempty"`
	Current *MergeConflictSnapshot `json:"current_conflict,omitempty"`
}

// RefreshMergeConflict checks one exact hold and folds a single fresh set of
// inputs if they changed. Admission uses the same operation when a saved
// resolution loses its input snapshot before the first attempt is reserved.
func (s *Store) RefreshMergeConflict(ctx context.Context, key MergeConflictKey, operation seam.OpaqueID, qualify MergeConflictQualifier) (MergeConflictRefreshReceipt, error) {
	if key.RunID == "" || key.TaskID == "" || key.HoldID == "" || operation == "" || qualify == nil {
		return MergeConflictRefreshReceipt{}, invalid("merge_conflict_unqualified", "Run, task, hold and orchestrator qualification are required.")
	}
	release, err := s.tryRunAdmission(ctx, key.RunID, true)
	if err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	run, err := s.admissionCopyRun(ctx, key.RunID)
	if err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	owner := mergeConflictOwner(run)
	if err := qualify(ctx, owner); err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	task, err := currentMergeConflict(run, key)
	if err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	inputErr := s.validateMergeInputs(ctx, run, task)
	if inputErr == nil {
		return s.currentMergeConflictRefresh(ctx, key, operation, owner, task.MergeConflict), nil
	}
	if !replaceableMergeInputs(inputErr) {
		return MergeConflictRefreshReceipt{}, inputErr
	}
	return s.supersedeMergeConflict(ctx, run, task, operation, inputErr, qualify)
}

func (s *Store) checkActiveMergeConflict(ctx context.Context, key MergeConflictKey, owner MergeConflictOwner) error {
	return s.admissionRead(ctx, key.RunID, func(r *runDoc) error {
		_, err := qualifiedMergeConflict(r, key, owner)
		return err
	})
}

func currentMergeConflict(run *runDoc, key MergeConflictKey) (*taskDoc, error) {
	if run.StopRequested {
		return nil, held("run_stop_requested", "The run was stopped; this merge hold is closed.")
	}
	t := run.task(key.TaskID)
	if t == nil || t.Current != "" || len(t.Attempts) != 0 || t.MergeConflict == nil || t.MergeConflict.ID != key.HoldID ||
		(t.State != "held" || t.MergeConflict.Resolution != nil) && (t.State != "ready" || t.MergeConflict.Resolution == nil) {
		return nil, held("merge_conflict_stale", "The task no longer has that merge hold.")
	}
	return t, nil
}

func replaceableMergeInputs(err error) bool {
	switch mergeResolutionCause(err) {
	case "start_predecessor_ref_moved", "start_predecessor_ref_missing", "merge_conflict_inputs_changed":
		return true
	default:
		return false
	}
}

func mergeSnapshot(key MergeConflictKey, owner MergeConflictOwner, c *mergeConflictDoc) MergeConflictSnapshot {
	return MergeConflictSnapshot{MergeConflictKey: key, Owner: owner, Base: c.Base, Predecessors: c.Predecessors, Pair: c.heldStart()}
}

func (s *Store) currentMergeConflictRefresh(ctx context.Context, key MergeConflictKey, operation seam.OpaqueID, owner MergeConflictOwner, hold *mergeConflictDoc) MergeConflictRefreshReceipt {
	snapshot := mergeSnapshot(key, owner, hold)
	s.admissionLogger(ctx).Info("DAG merge conflict refresh found current inputs", "module", "dag", "receipt", true,
		"run_id", key.RunID, "task_id", key.TaskID, "hold_id", key.HoldID, "operation_id", operation,
		"cause", "merge_conflict_inputs_unchanged", "effect", "returned_current_hold")
	return MergeConflictRefreshReceipt{MergeConflictKey: key, ID: seam.NewOpaqueID(), Outcome: "inputs_current", Current: &snapshot}
}

func (s *Store) supersedeMergeConflict(ctx context.Context, run *runDoc, task *taskDoc, operation seam.OpaqueID, cause error, qualify MergeConflictQualifier) (_ MergeConflictRefreshReceipt, err error) {
	old := task.MergeConflict
	key := MergeConflictKey{RunID: run.RunID, TaskID: task.ID, HoldID: old.ID}
	log := s.admissionLogger(ctx).With("module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID,
		"hold_id", old.ID, "operation_id", operation, "input_cause", mergeResolutionCause(cause),
		"into_commit", old.Into, "predecessor_tip", old.Tip)
	defer func() {
		if err != nil {
			log.Warn("DAG dependency merge refresh refused", "cause", mergeResolutionCause(err))
		}
	}()
	// A fresh fold needs every current predecessor. A missing or unfinished
	// input cannot silently turn into a no-op. Never carry a resolution over
	// different inputs, even if the newly conflicting pair is identical.
	if run.WorktreeBase == nil {
		return MergeConflictRefreshReceipt{}, held("merge_conflict_inputs_changed", "The run base is unavailable.")
	}
	start, parents, err := s.freshWorktreeStart(ctx, run, task)
	var next *mergeConflictRefusal
	if err != nil && !errors.As(err, &next) {
		return MergeConflictRefreshReceipt{}, err
	}
	inputs, preds, err := predecessorStartInputs(run, task)
	if err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	tips := make([]string, len(parents))
	for i, p := range parents {
		tips[i] = p.Tip
		inputs[i].Tip = p.Tip
	}
	owner := mergeConflictOwner(run)
	if qualify != nil {
		if err := qualify(ctx, owner); err != nil {
			return MergeConflictRefreshReceipt{}, err
		}
	}
	if err := gitworktree.ValidateStartInputs(ctx, log, *run.WorktreeBase, preds, tips); err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	receipt := MergeConflictRefreshReceipt{MergeConflictKey: key, ID: seam.NewOpaqueID(), Start: start, Outcome: "start_ready"}
	if next != nil {
		// Identical inputs that returned while refreshing keep the original
		// authority, including any resolution already accepted for them.
		if old.Base == next.record.Base && slices.Equal(old.Predecessors, inputs) {
			return s.currentMergeConflictRefresh(ctx, key, operation, owner, old), nil
		}
		nextKey := key
		nextKey.HoldID = next.record.ID
		snapshot := mergeSnapshot(nextKey, owner, next.record)
		receipt.Next, receipt.Outcome = &snapshot, "next_conflict"
	}
	observed := mergeConflictDoc{Base: *run.WorktreeBase, Predecessors: inputs}
	var nextID string
	if next != nil {
		nextID = next.record.ID
	}
	if err := ctx.Err(); err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	if err := s.admissionMutate(ctx, run.RunID, func(r *runDoc) error {
		t, err := currentMergeConflict(r, key)
		if err != nil {
			return err
		}
		if mergeConflictOwner(r) != owner {
			return held("merge_conflict_owner_changed", "The run's orchestrator identity changed during refresh.")
		}
		if !observed.matchesRunInputs(r, t) {
			return held("merge_conflict_inputs_changed", "The DAG predecessor attempts changed during refresh.")
		}
		t.LastMergeRefreshID = receipt.ID
		if next == nil {
			t.State, t.Reason, t.MergeConflict = "ready", "", nil
		} else {
			applyMergeConflict(r, t, next)
		}
		entry := r.appendLog("dependency_merge_superseded", string(task.ID), "",
			fmt.Sprintf("hold_id=%s next_hold_id=%s input_cause=%s outcome=%s start_commit=%s", old.ID, nextID, mergeResolutionCause(cause), receipt.Outcome, start), "")
		entry.CommandID, entry.ReceiptID = string(operation), string(receipt.ID)
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		return MergeConflictRefreshReceipt{}, err
	}
	if next != nil {
		s.logMergeConflict(ctx, run.RunID, task.ID, next.record)
	}
	log.Info("DAG dependency merge superseded", "receipt_id", receipt.ID, "next_hold_id", nextID, "outcome", receipt.Outcome, "start_commit", start)
	return receipt, nil
}
