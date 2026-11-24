package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeConflictOwner names the run's submitting authority and goal attribution.
// The host uses this identity to qualify the accepted orchestrator or its
// authorized successor. General DAG ruling authority is insufficient.
type MergeConflictOwner struct {
	Principal    string                      `json:"principal_id"`
	Parent       seam.ConversationCoordinate `json:"submitting_conversation"`
	GoalID       seam.OpaqueID               `json:"goal_id,omitempty"`
	GoalRevision uint64                      `json:"goal_revision,omitempty"`
}

// MergeConflictQualifier must authenticate the caller against the supplied
// owner. It runs under admission ownership but outside the run write lock.
type MergeConflictQualifier func(context.Context, MergeConflictOwner) error

type MergeConflictKey struct {
	RunID  seam.OpaqueID `json:"run_id"`
	TaskID seam.OpaqueID `json:"task_id"`
	HoldID string        `json:"hold_id"`
}

type MergeConflictSnapshot struct {
	MergeConflictKey
	Owner        MergeConflictOwner         `json:"owner"`
	Base         gitworktree.Base           `json:"base"`
	Predecessors []MergeConflictPredecessor `json:"predecessors"`
	Pair         gitworktree.HeldStart      `json:"pair"`
}

type MergeResolution struct {
	MergeConflictKey
	Into        string // exact pair supplied by the orchestrator
	Tip         string
	Commit      string // full local commit ID that contains both Into and Tip
	OperationID seam.OpaqueID
}

type MergeResolutionReceipt struct {
	MergeConflictKey
	ID         seam.OpaqueID `json:"id"`
	Into       string        `json:"into_commit"`
	Tip        string        `json:"predecessor_tip"`
	Outcome    string        `json:"outcome"`
	Commit     string        `json:"commit"`
	Start      string        `json:"start,omitempty"`
	NextHoldID string        `json:"next_hold_id,omitempty"`
}

// ReadMergeConflict returns the saved pair and recreates any pruned synthetic
// prefix locally. A replay failure returns the qualified snapshot and the cause.
func (s *Store) ReadMergeConflict(ctx context.Context, key MergeConflictKey, qualify MergeConflictQualifier) (MergeConflictSnapshot, error) {
	release, err := s.tryRunAdmission(ctx, key.RunID, true)
	if err != nil {
		return MergeConflictSnapshot{}, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	run, task, owner, err := s.loadMergeConflict(ctx, key, qualify)
	if err != nil {
		return MergeConflictSnapshot{}, err
	}
	c := task.MergeConflict
	snapshot := mergeSnapshot(key, owner, c)
	_, replayErr := s.replayMergeConflict(ctx, run, task)
	if err := qualify(ctx, owner); err != nil {
		return MergeConflictSnapshot{}, err
	}
	if replayErr == nil {
		replayErr = s.validateMergeInputs(ctx, run, task)
	}
	if err := s.checkActiveMergeConflict(ctx, key, owner); err != nil {
		return MergeConflictSnapshot{}, err
	}
	if replayErr != nil {
		s.admissionLogger(ctx).Warn("DAG dependency merge reconstruction refused", "module", "dag",
			"run_id", key.RunID, "task_id", key.TaskID, "hold_id", key.HoldID, "into_commit", c.Into,
			"predecessor_tip", c.Tip, "cause", mergeResolutionCause(replayErr))
	}
	return snapshot, replayErr
}

// ResolveMergeConflict records the next worktree start, or the next exact
// conflict and its notification debt, in one write. Advance retains ownership
// of first admission. Stop can settle the run during Git work and is checked
// again in the write that would consume the hold.
func (s *Store) ResolveMergeConflict(ctx context.Context, req MergeResolution, qualify MergeConflictQualifier) (_ MergeResolutionReceipt, err error) {
	log := s.log.With("module", "dag", "receipt", true, "run_id", req.RunID, "task_id", req.TaskID,
		"hold_id", req.HoldID, "operation_id", req.OperationID)
	defer func() {
		if err != nil {
			log.Warn("DAG dependency merge resolution refused", "cause", mergeResolutionCause(err))
		}
	}()
	if !gitworktree.IsCommitID(req.Commit) || req.OperationID == "" {
		return MergeResolutionReceipt{}, invalid("merge_resolution_incomplete", "A full local commit ID and accepted operation ID are required.")
	}
	log = log.With("resolution_commit", req.Commit)
	release, err := s.tryRunAdmission(ctx, req.RunID, true)
	if err != nil {
		return MergeResolutionReceipt{}, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	defer releaseAdmission(release, notices)
	run, task, owner, err := s.loadMergeConflict(ctx, req.MergeConflictKey, qualify)
	if err != nil {
		return MergeResolutionReceipt{}, err
	}
	c := task.MergeConflict
	log = log.With("into_commit", c.Into, "predecessor_tip", c.Tip, "owner_principal", owner.Principal,
		"owner_conversation_id", owner.Parent.ConversationID, "owner_standing_agent_id", owner.Parent.StandingAgentID,
		"owner_head_id", owner.Parent.HeadID, "owner_generation", owner.Parent.Generation, "goal_id", owner.GoalID, "goal_revision", owner.GoalRevision)
	if req.Into != c.Into || req.Tip != c.Tip {
		return MergeResolutionReceipt{}, held("merge_conflict_pair_mismatch", fmt.Sprintf("Hold %s replaces exactly %s into %s.", c.ID, c.Tip, c.Into))
	}
	parents, err := s.replayMergeConflict(ctx, run, task)
	if err != nil {
		return MergeResolutionReceipt{}, err
	}
	start, _, err := gitworktree.ContinueHeldStart(ctx, s.admissionLogger(ctx), c.Base, parents, c.heldStart(), req.Commit)
	receipt := MergeResolutionReceipt{MergeConflictKey: req.MergeConflictKey, ID: seam.NewOpaqueID(),
		Into: c.Into, Tip: c.Tip, Commit: req.Commit, Start: start, Outcome: "start_ready"}
	var next *mergeConflictRefusal
	if err != nil {
		var tail *gitworktree.StartConflictError
		if !errors.As(err, &tail) {
			return MergeResolutionReceipt{}, err
		}
		prefix := &gitworktree.ResolvedPrefix{Index: c.ConflictIndex, Commit: req.Commit}
		next, err = newMergeConflict(run, task, c.Predecessors, tail, prefix)
		if err != nil {
			return MergeResolutionReceipt{}, err
		}
		receipt.NextHoldID, receipt.Outcome = next.record.ID, "next_conflict"
	}
	if err := s.checkActiveMergeConflict(ctx, req.MergeConflictKey, owner); err != nil {
		return MergeResolutionReceipt{}, err
	}
	if err := qualify(ctx, owner); err != nil {
		return MergeResolutionReceipt{}, err
	}
	if err := s.validateMergeInputs(ctx, run, task); err != nil {
		return MergeResolutionReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return MergeResolutionReceipt{}, err
	}
	if err := s.admissionMutate(ctx, req.RunID, func(r *runDoc) error {
		t, err := qualifiedMergeConflict(r, req.MergeConflictKey, owner)
		if err != nil {
			return err
		}
		if next != nil {
			applyMergeConflict(r, t, next)
		} else {
			t.MergeConflict.Resolution = &receipt
			t.MergeConflict.NotificationOwed = false
			t.State, t.Reason = "ready", ""
		}
		detail := fmt.Sprintf("hold_id=%s into_commit=%s predecessor_tip=%s resolution_commit=%s outcome=%s start_commit=%s next_hold_id=%s", c.ID, c.Into, c.Tip, req.Commit, receipt.Outcome, start, receipt.NextHoldID)
		entry := r.appendLog("dependency_merge_resolved", string(req.TaskID), "", detail, "")
		entry.CommandID, entry.ReceiptID = string(req.OperationID), string(receipt.ID)
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		return MergeResolutionReceipt{}, err
	}
	if next != nil {
		s.logMergeConflict(ctx, req.RunID, req.TaskID, next.record)
	}
	queueAdmissionNotice(ctx, func() {
		log.Info("DAG dependency merge resolution recorded", "receipt_id", receipt.ID, "outcome", receipt.Outcome,
			"start_commit", receipt.Start, "next_hold_id", receipt.NextHoldID)
	})
	return receipt, nil
}

func mergeConflictOwner(r *runDoc) MergeConflictOwner {
	return MergeConflictOwner{Principal: r.Principal, Parent: r.Parent, GoalID: r.GoalID, GoalRevision: r.GoalRevision}
}

func (s *Store) loadMergeConflict(ctx context.Context, key MergeConflictKey, qualify MergeConflictQualifier) (*runDoc, *taskDoc, MergeConflictOwner, error) {
	if key.RunID == "" || key.TaskID == "" || key.HoldID == "" || qualify == nil {
		return nil, nil, MergeConflictOwner{}, invalid("merge_conflict_unqualified", "Run, task, hold and orchestrator qualification are required.")
	}
	run, err := s.admissionCopyRun(ctx, key.RunID)
	if err != nil {
		return nil, nil, MergeConflictOwner{}, err
	}
	owner := mergeConflictOwner(run)
	if err := qualify(ctx, owner); err != nil {
		return nil, nil, MergeConflictOwner{}, err
	}
	task, err := activeMergeConflict(run, key)
	return run, task, owner, err
}

func qualifiedMergeConflict(run *runDoc, key MergeConflictKey, owner MergeConflictOwner) (*taskDoc, error) {
	if mergeConflictOwner(run) != owner {
		return nil, held("merge_conflict_owner_changed", "The run's orchestrator identity changed while using the hold.")
	}
	return activeMergeConflict(run, key)
}

func activeMergeConflict(run *runDoc, key MergeConflictKey) (*taskDoc, error) {
	t, err := currentMergeConflict(run, key)
	if err != nil {
		return nil, err
	}
	if t.MergeConflict.Resolution != nil {
		return nil, held("merge_conflict_stale", "The task no longer has that unresolved merge hold.")
	}
	if !t.MergeConflict.matchesRunInputs(run, t) {
		return nil, held("merge_conflict_inputs_changed", "The recorded DAG base or predecessor attempts changed.")
	}
	return t, nil
}

func (c *mergeConflictDoc) heldStart() gitworktree.HeldStart {
	return gitworktree.HeldStart{Index: c.ConflictIndex, Into: c.Into, Tip: c.Tip, Files: c.Files, Prefix: c.Prefix}
}

func (s *Store) validateMergeInputs(ctx context.Context, run *runDoc, task *taskDoc) error {
	_, _, err := s.mergeInputs(ctx, run, task)
	return err
}

func (s *Store) mergeInputs(ctx context.Context, run *runDoc, task *taskDoc) ([]gitworktree.Predecessor, []string, error) {
	c := task.MergeConflict
	if !c.matchesRunInputs(run, task) {
		return nil, nil, held("merge_conflict_inputs_changed", "The recorded DAG base or predecessor attempts changed.")
	}
	_, preds, err := predecessorStartInputs(run, task)
	if err != nil {
		return nil, nil, err
	}
	tips := make([]string, len(c.Predecessors))
	for i, p := range c.Predecessors {
		tips[i] = p.Tip
	}
	err = gitworktree.ValidateStartInputs(ctx, s.admissionLogger(ctx), c.Base, preds, tips)
	return preds, tips, err
}

func (s *Store) replayMergeConflict(ctx context.Context, run *runDoc, task *taskDoc) ([]gitworktree.PredecessorStart, error) {
	preds, tips, err := s.mergeInputs(ctx, run, task)
	if err != nil {
		return nil, err
	}
	c := task.MergeConflict
	return gitworktree.ReplayHeldStart(ctx, s.admissionLogger(ctx), c.Base, preds, tips, c.heldStart())
}

func (s *Store) resolvedWorktreeStart(ctx context.Context, run *runDoc, task *taskDoc) (string, []gitworktree.PredecessorStart, error) {
	c := task.MergeConflict
	if c.Resolution == nil {
		return "", nil, held(causeDependencyMergeConflict, task.Reason)
	}
	parents, err := s.replayMergeConflict(ctx, run, task)
	if err == nil {
		var start string
		start, parents, err = gitworktree.ContinueHeldStart(ctx, s.admissionLogger(ctx), c.Base, parents, c.heldStart(), c.Resolution.Commit)
		switch {
		case err == nil && start == c.Resolution.Start:
			if err = s.validateMergeInputs(ctx, run, task); err == nil {
				s.admissionLogger(ctx).Info("DAG resolved worktree start verified", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
					"hold_id", c.ID, "receipt_id", c.Resolution.ID, "resolution_commit", c.Resolution.Commit, "start_commit", start)
				return start, parents, nil
			}
		case err == nil:
			err = held("merge_resolution_start_changed", fmt.Sprintf("Recorded start %s replayed as %s.", c.Resolution.Start, start))
		default:
			var tail *gitworktree.StartConflictError
			if errors.As(err, &tail) {
				err = held("merge_resolution_start_changed", fmt.Sprintf("Recorded start %s now conflicts: %s", c.Resolution.Start, tail))
			}
		}
	}
	s.admissionLogger(ctx).Warn("DAG resolved worktree start refused", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
		"hold_id", c.ID, "resolution_commit", c.Resolution.Commit, "start_commit", c.Resolution.Start, "cause", mergeResolutionCause(err))
	return "", parents, err
}

func mergeResolutionCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}
