package review

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// observeMergedWorktree checks the actual destination, including after the
// task checkout was removed. A commit on the task branch alone is not landed.
func observeMergedWorktree(ctx context.Context, p Proposal, receipt LandingReceipt) (seam.ReviewRecovery, bool, error) {
	out := seam.ReviewRecovery{State: "unresolved", Commit: receipt.Commit}
	if p.Worktree == nil || receipt.Commit == "" {
		return out, false, nil
	}
	w := p.Worktree
	if p.Snapshot.BaseCommit != w.BaseCommit {
		return out, true, errors.New("review: retained worktree snapshot does not cover its run base")
	}
	retained := p
	retained.Snapshot.Repository = w.Repo
	if err := verifyLandedCommit(ctx, retained, receipt.Commit); err != nil {
		return out, true, err
	}
	base, err := gitText(ctx, w.Repo, "rev-parse", "--verify", w.BaseRef+"^{commit}")
	if err != nil {
		return out, true, err
	}
	if _, err = gitBytes(ctx, w.Repo, "merge-base", "--is-ancestor", receipt.Commit, base); err != nil {
		return out, false, nil
	}
	out.State, out.ObservedHead, out.Reason = "landed", base, "The exact approved commit is present in the destination branch history."
	return out, true, nil
}
