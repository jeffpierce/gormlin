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
	if err := tryWorktreeOffer(ctx, &s.offering); err != nil {
		return err
	}
	ctx, notices := beginAdmissionNotices(ctx)
	var use *deletionGuardUse
	defer s.releaseOffering(notices, &use)
	use, err := s.worktreeOfferUses.begin("worktree_offer_closing", "DAG worktree offers are closing; retry later.")
	if err != nil {
		return err
	}
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	if err = use.retainForOffer(ctx, jobs); err != nil {
		return err
	}
	run, err := s.admissionCopyRun(ctx, runID)
	if err != nil {
		return err
	}
	for _, t := range run.Tasks {
		for _, a := range t.Attempts {
			if t.State == "held" || a.Worktree == nil || a.Worktree.State != "active" || a.State != "completed" || t.Current != a.ID {
				continue
			}
			// Read before the offer: an empty worktree's branch is gone after it.
			base, tip := s.worktreeTip(ctx, run, a)
			state, proposal, cause := s.offerWithRetry(ctx, run, t, a)
			errText := ""
			if cause != nil {
				cause = s.nameMovedBranch(ctx, run, a, cause)
				errText = cause.Error()
				// The status entry (worktree.state=offer_failed, worktree.error) and the run log carry it;
				// no child-result path exists for a task whose result was already captured.
				s.admissionLogger(ctx).Warn("DAG worktree offer failed; no review changeset for this task", "module", "dag", "run_id", runID, "task_id", t.ID, "attempt_id", a.ID,
					"branch", a.Worktree.Branch, "state", state, "cause", errText)
			}
			if err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
				_, ra := r.attempt(a.ID)
				if ra == nil || ra.Worktree == nil || ra.Worktree.State != "active" {
					return errNoChange
				}
				ra.Worktree.State, ra.Worktree.ProposalID, ra.Worktree.Error = state, proposal, errText
				r.appendLog("worktree_"+state, string(t.ID), string(a.ID), errText, "")
				r.touch()
				return nil
			}); err != nil {
				return err
			}
			s.admissionLogger(ctx).Info("DAG worktree task-end outcome", "module", "dag", "run_id", runID, "task_id", t.ID, "attempt_id", a.ID,
				"branch", a.Worktree.Branch, "base_commit", base, "start_commit", a.Worktree.start(run), "branch_tip", tip, "state", state, "proposal_id", proposal, "cause", errText)
		}
	}
	return nil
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
		Worktree: seam.WorktreeOrigin{Repo: run.WorktreeBase.Repo, CommonDir: run.WorktreeBase.CommonDir, BaseRef: run.WorktreeBase.Ref, BaseCommit: run.WorktreeBase.Commit, Path: a.Worktree.Path, Branch: a.Worktree.Branch}})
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
// task-end receipt. An unreadable tip is logged as such, never guessed.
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
