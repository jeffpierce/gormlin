package review

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type releasedWorktreeCleaner interface {
	CleanupReleasedWorktree(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, seam.WorktreeOrigin) error
}

// retryReleasedWorktreeRemoval transfers a landed checkout's failed removal
// to the DAG lifecycle, which records it before retrying and on later startup.
func (s *Store) retryReleasedWorktreeRemoval(ctx context.Context, proposal Proposal, cause string) string {
	const removeFailed = "landed; worktree not removed:"
	if proposal.Worktree == nil || !strings.HasPrefix(cause, removeFailed) {
		return cause
	}
	cleaner, ok := s.worktrees.(releasedWorktreeCleaner)
	if !ok {
		s.log.WarnContext(ctx, "review landed worktree cleanup authority unavailable", "module", "review", "proposal_id", proposal.ID, "path", proposal.Worktree.Path, "cause", cause)
		return cause
	}
	if err := cleaner.CleanupReleasedWorktree(ctx, proposal.RunID, proposal.TaskID, proposal.AttemptID, proposal.ID, *proposal.Worktree); err != nil {
		s.log.InfoContext(ctx, "review landed worktree cleanup deferred", "module", "review", "proposal_id", proposal.ID, "path", proposal.Worktree.Path, "cause", err.Error())
		return cause
	}
	return ""
}
