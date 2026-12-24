package dag

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// offerFinishedWorktrees offers each completed attempt's worktree through the
// review flow, one changeset per task. A worktree is offered once: its state
// moves out of "active" whatever the outcome, and a failed offer is recorded
// on the attempt for the run owner rather than retried on every reconcile; a
// transient failure is first retried a bounded number of times in place
// (offerWithRetry). A
// refused discard (the branch or worktree holds work) is such a failure.
func (s *Store) offerFinishedWorktrees(ctx context.Context, runID seam.OpaqueID) error {
	_, err := s.offerFinishedWorktreesCounted(ctx, runID)
	return err
}

// offerCounts is what one offer pass did: offers the DAG saved as offered or
// empty, failed offers whose record the DAG saved (failure is the first one's
// cause), and offers whose proposal or discard the review authority kept. kept
// can exceed saved when a DAG save fails or is busy after review persisted.
type offerCounts struct {
	saved, failed, kept, refused int
	failure                      seam.Cause
	failureUnit                  *diag.Unit // the first failure's unit, ended once its notice is released
}

// offerFinishedWorktreesCounted offers as offerFinishedWorktrees does and
// reports what it saved and what the review authority kept.
func (s *Store) offerFinishedWorktreesCounted(ctx context.Context, runID seam.OpaqueID) (n offerCounts, err error) {
	if err := tryWorktreeOffer(ctx, &s.offering); err != nil {
		return n, err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	var use *deletionGuardUse
	defer s.releaseOffering(notices, &use)
	use, err = s.worktreeOfferUses.begin("worktree_offer_closing", "DAG worktree offers are closing; retry later.")
	if err != nil {
		return n, err
	}
	jobs, err := s.jobs()
	if err != nil {
		return n, err
	}
	if err = use.retainForOffer(ctx, jobs); err != nil {
		return n, err
	}
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return n, err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if t.State == "held" || a.Worktree == nil || a.Worktree.State != "active" || a.State != "completed" || t.Current != a.ID {
				continue
			}
			end, ok, err := s.offerAttemptWorktree(ctx, run, t, a)
			switch {
			case ok && end.runOwnerRefusal():
				n.refused++
			case ok && end.recordedFailure():
				if n.failed++; n.failure.IsZero() {
					n.failure, n.failureUnit = end.cause, end.unit
				}
			case ok:
				n.saved++
			}
			if end.reviewKept() {
				n.kept++
			}
			if err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// offerAttemptWorktree offers one finished attempt's worktree and saves the
// outcome on the attempt. It is one unit (dag.worktree.offer) whose event is
// written after that save and carries both outcomes (classifyOffer). A failed offer is saved too (worktree.state
// offer_failed, worktree.error, the run log) and its event is a failure with
// the cause. The task's result was already captured, so the parent is told by a
// notice of its own (hold_wake.go) and the operator by the event.
func (s *Store) offerAttemptWorktree(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) (end offerEnd, saved bool, err error) {
	ctx, unit := startDAGUnit(ctx, s.log, unitWorktreeOffer)
	defer endAfterRelease(ctx, unit, &err)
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
		if state == "offer_failed" {
			r.oweNotice(seam.DAGNoticeOffer, r.task(t.ID), a.ID, int64(a.Ordinal), fmt.Sprintf("the task finished and its work is kept, but nothing was offered for review.\n\nCause: %s\n\n"+
				"The committed work is on branch %s at commit %s. Changes that were not committed are in the worktree %s. The offer is not tried again: read or merge that branch yourself.",
				cutText(errText, 2048), a.Worktree.Branch, tip, a.Worktree.Path))
		}
		r.touch()
		saved = true
		return nil
	})
	stop()
	end = classifyOffer(state, proposal, cause, saved, err)
	end.unit = unit
	end.apply(unit)
	if err != nil {
		return end, false, err
	}
	return end, saved, nil
}

func (s *Store) offerOne(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) (state string, proposal seam.OpaqueID, cause error) {
	if s.offerer == nil || run.WorktreeBase == nil || a.Admission == nil {
		return "offer_failed", "", invalid(causeOfferAuthority, "Review offer authority is unavailable for this worktree.")
	}
	if s.inheritedOnly(ctx, run, t, a) {
		return s.discardUnchanged(ctx, run, a, a.Worktree.StartCommit)
	}
	title := t.Spec.Title
	if title == "" {
		title = t.Key
	}
	id, err := s.offerer.OfferWorktree(ctx, seam.WorktreeOffer{Principal: seam.OpaqueID(run.Principal), RunID: run.RunID, TaskID: t.ID, AttemptID: a.ID,
		StandingAgentID: a.Admission.Child.StandingAgentID, Intent: run.Title + ": " + title,
		Worktree: seam.WorktreeOrigin{Repo: run.WorktreeBase.Repo, CommonDir: run.WorktreeBase.CommonDir, BaseRef: run.WorktreeBase.Ref, BaseCommit: run.WorktreeBase.Commit, Path: a.Worktree.Path, Branch: a.Worktree.Branch}})
	if err != nil {
		return "offer_failed", "", err
	}
	if id != "" {
		return "offered", id, nil
	}
	// Nothing differs from base, so there is no changeset.
	return s.discardUnchanged(ctx, run, a, run.WorktreeBase.Commit)
}

// discardUnchanged removes a worktree with nothing to review. Discard keeps the
// worktree and branch, and says why, unless the branch is still at base and the
// worktree is clean: only that is "empty". One that holds only files git ignores
// stays as "retained_dirty"; that is no failed offer.
func (s *Store) discardUnchanged(ctx context.Context, run *runDoc, a *attemptDoc, base string) (state string, proposal seam.OpaqueID, cause error) {
	err := gitworktree.Discard(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, a.Worktree.Path, a.Worktree.Branch, base)
	var typed seam.TypedError
	switch {
	case err == nil:
		return "empty", "", nil
	case errors.As(err, &typed) && typed.UnderlyingCause.Type == gitworktree.CauseIgnoredFiles:
		return "retained_dirty", "", nil
	}
	return "offer_failed", "", err
}

// worktreeTip names the run base commit and the attempt branch's tip for the
// offer's event. An unreadable tip is logged as such, never guessed.
func (s *Store) worktreeTip(ctx context.Context, run *runDoc, a *attemptDoc) (base, tip string) {
	if run.WorktreeBase == nil {
		return "", ""
	}
	return run.WorktreeBase.Commit, tipText(gitworktree.BranchTip(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, a.Worktree.Branch))
}
