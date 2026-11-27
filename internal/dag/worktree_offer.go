package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// offerFinishedWorktrees offers each completed attempt's worktree through the
// review flow, one changeset per task. A worktree is offered once: its state
// moves out of "active" whatever the outcome, and a failed offer is recorded
// on the attempt for the operator rather than retried on every reconcile; a
// transient failure is first retried a bounded number of times in place
// (offerWithRetry). A
// refused discard (the branch or worktree holds work) is such a failure.
func (s *Store) offerFinishedWorktrees(ctx context.Context, runID seam.OpaqueID) error {
	_, err := s.offerFinishedWorktreesCounted(ctx, runID)
	return err
}

// offerFinishedWorktreesCounted offers as offerFinishedWorktrees does and
// reports how many offer outcomes it saved.
func (s *Store) offerFinishedWorktreesCounted(ctx context.Context, runID seam.OpaqueID) (saved int, err error) {
	if err := tryWorktreeOffer(ctx, &s.offering); err != nil {
		return 0, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	var use *deletionGuardUse
	defer s.releaseOffering(notices, &use)
	use, err = s.worktreeOfferUses.begin("worktree_offer_closing", "DAG worktree offers are closing; retry later.")
	if err != nil {
		return 0, err
	}
	jobs, err := s.jobs()
	if err != nil {
		return 0, err
	}
	if err = use.retainForOffer(ctx, jobs); err != nil {
		return 0, err
	}
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return 0, err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if a.Worktree == nil || a.Worktree.State != "active" || a.State != "completed" || t.Current != a.ID {
				continue
			}
			ok, err := s.offerAttemptWorktree(ctx, run, t, a)
			if ok {
				saved++
			}
			if err != nil {
				return saved, err
			}
		}
	}
	return saved, nil
}

// offerAttemptWorktree offers one finished attempt's worktree and saves the
// outcome on the attempt. It is one unit (dag.worktree.offer) whose event is
// written after that save. A failed offer is saved too (worktree.state
// offer_failed, worktree.error, the run log) and its event is a failure with
// the cause: no child-result path exists for a task whose result was already
// captured, so the event is where the operator learns there is no changeset.
func (s *Store) offerAttemptWorktree(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) (saved bool, err error) {
	ctx, unit := startDAGUnit(ctx, s.admissionLogger(ctx), unitWorktreeOffer)
	defer unit.End(&err)
	defer settleUnitOnError(unit, seam.PhaseCommit, &err)
	unit.Set("run_id", string(run.RunID))
	unit.Set("task_id", string(t.ID))
	unit.Set("attempt_id", string(a.ID))
	unit.Set("branch", a.Worktree.Branch)
	unit.Set("start_commit", a.Worktree.start(run))
	// Read before the offer: an empty worktree's branch is gone after it.
	stop := unit.Stage("read_tip")
	base, tip := s.worktreeTip(ctx, run, a)
	stop()
	unit.Set("base_commit", base)
	unit.Set("branch_tip", tip)
	stop = unit.Stage("offer")
	state, proposal, cause := s.offerWithRetry(ctx, run, t, a)
	stop()
	errText := ""
	if cause != nil {
		cause = s.nameMovedBranch(ctx, run, a, cause)
		errText = cause.Error()
	}
	unit.Set("state", state)
	unit.Set("proposal_id", string(proposal))
	stop = unit.Stage("save")
	err = s.admissionMutate(ctx, run.RunID, func(r *runDoc) error {
		saved = false
		_, ra := r.attempt(a.ID)
		if ra == nil || ra.Worktree == nil || ra.Worktree.State != "active" {
			return errNoChange
		}
		ra.Worktree.State, ra.Worktree.ProposalID, ra.Worktree.Error = state, proposal, errText
		r.appendLog("worktree_"+state, string(t.ID), string(a.ID), errText, "")
		r.touch()
		saved = true
		return nil
	})
	stop()
	if err != nil {
		return false, err
	}
	switch {
	case !saved:
		// Another pass recorded this attempt's offer first; what this pass's
		// own offer left behind is not known.
		unit.SetOutcome(seam.UnitOutcomeSuperseded)
		unit.SetEffect(seam.EffectUnknown)
	case cause != nil:
		unit.SetOutcome(seam.UnitOutcomeFailed)
		unit.SetCause(diagnosticUnitCause(seam.PhaseReconciliation, cause))
		unit.SetEffect(seam.EffectUnknown) // the offer or discard may have begun
	default:
		unit.SetEffect(seam.EffectCommitted)
	}
	return saved, nil
}

func (s *Store) offerOne(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) (state string, proposal seam.OpaqueID, cause error) {
	if s.offerer == nil || run.WorktreeBase == nil || a.Admission == nil {
		return "offer_failed", "", invalid("worktree_offer_authority", "Review offer authority is unavailable for this worktree.")
	}
	if s.inheritedOnly(ctx, run, t, a) {
		if err := gitworktree.Discard(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, a.Worktree.Path, a.Worktree.Branch, a.Worktree.StartCommit); err != nil {
			return "offer_failed", "", err
		}
		return "empty", "", nil
	}
	title := t.Spec.Title
	if title == "" {
		title = t.Key
	}
	id, err := s.offerer.OfferWorktree(ctx, seam.WorktreeOffer{Principal: seam.OpaqueID(run.Principal), RunID: run.RunID, TaskID: t.ID, AttemptID: a.ID,
		StandingAgentID: a.Admission.Child.StandingAgentID, Intent: run.Title + ": " + title,
		Worktree: seam.WorktreeOrigin{Repo: run.WorktreeBase.Repo, BaseRef: run.WorktreeBase.Ref, BaseCommit: run.WorktreeBase.Commit, Path: a.Worktree.Path, Branch: a.Worktree.Branch}})
	if err != nil {
		return "offer_failed", "", err
	}
	if id != "" {
		return "offered", id, nil
	}
	// Nothing differs from base, so there is no changeset. Discard keeps the
	// worktree and branch, and says why, unless the branch is still at base and
	// the worktree is clean: only that is "empty".
	if err = gitworktree.Discard(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, a.Worktree.Path, a.Worktree.Branch, run.WorktreeBase.Commit); err != nil {
		return "offer_failed", "", err
	}
	return "empty", "", nil
}

// worktreeTip names the run base commit and the attempt branch's tip for the
// offer's event. An unreadable tip is logged as such, never guessed.
func (s *Store) worktreeTip(ctx context.Context, run *runDoc, a *attemptDoc) (base, tip string) {
	if run.WorktreeBase == nil {
		return "", ""
	}
	tip, err := gitworktree.BranchTip(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, a.Worktree.Branch)
	if err != nil {
		tip = "unreadable: " + err.Error()
	}
	return run.WorktreeBase.Commit, tip
}
