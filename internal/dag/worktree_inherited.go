package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// inheritedOnly reports that a dependent's finished worktree holds only the
// predecessors' code it started with: its branch tip and HEAD are still the
// start commit and nothing is uncommitted. Such a worktree is "empty": the
// predecessors offer their own changesets, so offering it would duplicate
// theirs. A dependent with work of its own is offered against the run base, so
// its changeset shows everything landing its branch would merge.
func (s *Store) inheritedOnly(ctx context.Context, run *runDoc, t *taskDoc, a *attemptDoc) bool {
	start := a.Worktree.StartCommit
	if start == "" || run.WorktreeBase == nil || start == run.WorktreeBase.Commit {
		return false
	}
	log := s.admissionLogger(ctx)
	tip, err := gitworktree.BranchTip(ctx, log, run.WorktreeBase.Repo, a.Worktree.Branch)
	if err != nil || tip != start {
		return false
	}
	paths, head, err := gitworktree.ChangedPaths(ctx, log, a.Worktree.Path, start)
	if err != nil || head != start || len(paths) > 0 {
		return false
	}
	log.Info("DAG worktree holds only its predecessors' code; no changeset offered", "module", "dag", "run_id", run.RunID, "task_id", t.ID,
		"attempt_id", a.ID, "branch", a.Worktree.Branch, "start_commit", start, "base_commit", run.WorktreeBase.Commit)
	return true
}
