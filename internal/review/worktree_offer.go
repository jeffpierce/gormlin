package review

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.WorktreeOfferer = (*Store)(nil)

// SetWorktreeResolver installs the DAG answer to which worktree an attempt
// edits in, so a proposal the worker publishes itself carries the origin it
// must be merged from.
func (s *Store) SetWorktreeResolver(r seam.WorktreeResolver) { s.worktrees = r }

// OfferWorktree makes the finished attempt worktree that task one changeset.
// If the worker already published a proposal for the attempt, that proposal is
// the changeset and is returned unchanged. If the worktree has no changes it
// returns an empty ID: there is nothing to review.
func (s *Store) OfferWorktree(ctx context.Context, offer seam.WorktreeOffer) (seam.OpaqueID, error) {
	if s == nil || s.book == nil {
		return "", fmt.Errorf("review: worktree offer authority unavailable")
	}
	var existing seam.OpaqueID
	if err := s.book.with(func() error {
		for _, p := range s.book.proposals {
			if p.Proposal.AttemptID == offer.AttemptID && p.Proposal.RunID == offer.RunID {
				existing = p.Proposal.ID
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	if existing != "" {
		s.log.InfoContext(ctx, "review worktree offer: worker already published", "module", "review", "run_id", offer.RunID,
			"task_id", offer.TaskID, "attempt_id", offer.AttemptID, "proposal_id", existing)
		return existing, nil
	}
	// Everything since the run base commit is the worker's: what it committed
	// on its branch and what it left uncommitted or untracked.
	base := offer.Worktree.BaseCommit
	paths, head, err := gitworktree.ChangedPaths(ctx, s.log, offer.Worktree.Path, base)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		s.log.InfoContext(ctx, "review worktree offer: no changes", "module", "review", "run_id", offer.RunID, "task_id", offer.TaskID, "attempt_id", offer.AttemptID,
			"branch", offer.Worktree.Branch, "base_commit", base, "branch_tip", head)
		return "", nil
	}
	if len(paths) > MaxFiles {
		return "", fmt.Errorf("review: worktree %s changed %d files since base %s; a changeset holds at most %d", offer.Worktree.Branch, len(paths), base, MaxFiles)
	}
	snapshot, err := CaptureWorktree(ctx, offer.Worktree.Path, base, paths)
	if err != nil {
		return "", err
	}
	origin := offer.Worktree
	proposal := Proposal{ID: seam.NewOpaqueID(), RunID: offer.RunID, TaskID: offer.TaskID, AttemptID: offer.AttemptID, StandingAgentID: offer.StandingAgentID,
		Intent: offer.Intent, State: "proposed", Revision: 1, CreatedAt: time.Now().UTC(), Snapshot: snapshot, Worktree: &origin}
	err = s.book.with(func() error {
		s.book.addProposal(&proposalRow{Principal: string(offer.Principal), OriginKind: "worker_proposal", Proposal: proposal})
		return nil
	})
	if err != nil {
		return "", err
	}
	s.log.InfoContext(ctx, "review worktree offer: changeset published", "module", "review", "proposal_id", proposal.ID, "run_id", offer.RunID,
		"task_id", offer.TaskID, "attempt_id", offer.AttemptID, "branch", origin.Branch, "base_commit", base, "branch_tip", head, "digest", snapshot.Digest, "files", len(snapshot.Files))
	return proposal.ID, nil
}

// verifyWorktreeAttempt requalifies a task-end changeset, which has no worker
// tool identity, through the DAG: its attempt must still be the current one of
// its task and still own the very worktree the changeset was taken from.
func (s *Store) verifyWorktreeAttempt(row proposalRow) error {
	p := row.Proposal
	if s.worktrees == nil || p.Worktree == nil {
		return fmt.Errorf("review: task-end changeset %s has no worktree authority to requalify it", p.ID)
	}
	current, err := s.worktrees.WorktreeOf(p.RunID, p.TaskID, p.AttemptID)
	if err != nil {
		return err
	}
	if current == nil || *current != *p.Worktree {
		return fmt.Errorf("review: the attempt that produced changeset %s no longer owns worktree %s", p.ID, p.Worktree.Branch)
	}
	return nil
}
