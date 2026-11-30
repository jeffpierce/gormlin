package review

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// settleWorktree finishes the landing of a worktree changeset. The approved
// bytes are already a commit on the task branch (receipt.Commit); this merges
// that branch onto the base branch and, once merged, removes the worktree (the
// branch stays). A conflict is never resolved: nothing is merged, the worktree
// stays for the operator, and the outcome names the files.
func settleWorktree(ctx context.Context, log *slog.Logger, proposal Proposal, receipt *LandingReceipt) (state, proposalState, cause string) {
	w := proposal.Worktree
	if proposal.Snapshot.BaseCommit != w.BaseCommit {
		return "failed", "failed", "review: approved snapshot does not cover the recorded worktree base"
	}
	if err := verifyLandedCommit(ctx, proposal, receipt.Commit); err != nil {
		return "interrupted", "interrupted", err.Error()
	}
	message := proposal.Intent + "\n\nGormlin-Review: " + string(proposal.ID) + "\nGormlin-Task-Branch: " + w.Branch
	commit, err := gitworktree.MergeExact(ctx, log, w.Repo, w.BaseRef, w.Branch, receipt.Commit, message)
	var conflict *gitworktree.ConflictError
	switch {
	case errors.As(err, &conflict):
		log.Info("review worktree merge conflict", "module", "review", "receipt", true, "proposal_id", proposal.ID, "branch", w.Branch, "base_ref", w.BaseRef, "files", conflict.Files)
		return "failed", "failed", conflict.Error()
	case err != nil:
		log.Warn("review worktree merge failed", "module", "review", "proposal_id", proposal.ID, "branch", w.Branch, "base_ref", w.BaseRef, "cause", err.Error(), "effect", "proposal not landed; branch kept")
		return "failed", "failed", err.Error()
	}
	receipt.MergeCommit = commit
	log.Info("review worktree merged", "module", "review", "proposal_id", proposal.ID, "branch", w.Branch, "base_ref", w.BaseRef, "merge_commit", commit)
	tip, tipErr := gitworktree.BranchTip(ctx, log, w.Repo, w.Branch)
	if tipErr != nil || tip != receipt.Commit {
		log.Warn("review worktree changed after approved merge", "module", "review", "proposal_id", proposal.ID, "branch", w.Branch, "approved_commit", receipt.Commit, "branch_tip", tip, "cause", tipErr, "effect", "approved commit landed; newer worktree kept")
		return "completed", "landed", "approved commit landed; changed worktree kept"
	}
	if err = gitworktree.Remove(ctx, log, w.Repo, w.Path); err != nil {
		log.Info("review worktree removal deferred to next host-startup sweep", "module", "review", "run_id", proposal.RunID, "task_id", proposal.TaskID,
			"attempt_id", proposal.AttemptID, "proposal_id", proposal.ID, "path", w.Path, "cause", err.Error())
		return "completed", "landed", "landed; worktree not removed: " + err.Error()
	}
	log.Info("review worktree removed", "module", "review", "run_id", proposal.RunID, "task_id", proposal.TaskID,
		"attempt_id", proposal.AttemptID, "proposal_id", proposal.ID, "path", w.Path, "branch_kept", w.Branch)
	return "completed", "landed", ""
}
