package dag

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// causeDependencyMergeConflict holds a dependent whose predecessors' branches
// do not merge. The task stays held with no attempt and admission is tried
// again on later passes, so a fix committed on a predecessor branch releases it.
const causeDependencyMergeConflict = "dependency_merge_conflict"

// worktreeStart is the commit a task's new worktree starts at, so a dependent
// contains its predecessors' code: the run base, moved to or merged with each
// predecessor's current-attempt branch tip in depends_on order. It runs before
// any worktree effect, so a conflict refuses admission with nothing to undo.
func (s *Store) worktreeStart(ctx context.Context, run *runDoc, task *taskDoc) (string, []gitworktree.PredecessorStart, error) {
	var preds []gitworktree.Predecessor
	seen := map[string]bool{}
	for _, e := range run.Edges { // depends_on order (create.go)
		pt := run.task(e.Parent)
		if e.Child != task.ID || pt == nil || seen[string(pt.ID)] {
			continue
		}
		seen[string(pt.ID)] = true
		pa := run.currentAttempt(pt)
		if pa == nil || pa.Worktree == nil {
			s.admissionLogger(ctx).Info("DAG predecessor has no worktree to start from", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
				"predecessor_task", pt.Key, "effect", "contributes nothing to the dependent's start")
			continue
		}
		preds = append(preds, gitworktree.Predecessor{Task: pt.Key, Branch: pa.Worktree.Branch, Path: pa.Worktree.Path})
	}
	if len(preds) == 0 {
		return run.WorktreeBase.Commit, nil, nil
	}
	start, parents, err := gitworktree.ResolveStart(ctx, s.admissionLogger(ctx), *run.WorktreeBase, preds)
	var conflict *gitworktree.StartConflictError
	if errors.As(err, &conflict) {
		s.admissionLogger(ctx).Warn("DAG dependent held: its predecessors' branches conflict", "module", "dag", "receipt", true, "run_id", run.RunID,
			"task_id", task.ID, "task", task.Key, "predecessor_task", conflict.Task, "predecessor_branch", conflict.Branch, "predecessor_tip", conflict.Tip,
			"into_commit", conflict.Into, "files", conflict.Files, "effect", "no worktree or attempt created; task held and admission retried on later passes")
		return "", parents, held(causeDependencyMergeConflict, conflictHoldText(conflict))
	}
	return start, parents, err
}

// conflictHoldText is the bounded hold reason: the files and both commits.
func conflictHoldText(c *gitworktree.StartConflictError) string {
	text := fmt.Sprintf("%s: predecessor %s at %.12s does not merge into %.12s; conflicting files: %s. Commit a resolution on a predecessor branch to release it, or stop the run",
		causeDependencyMergeConflict, c.Task, c.Tip, c.Into, strings.Join(c.Files, ", "))
	return cutText(text, maxConflictHoldText)
}

const maxConflictHoldText = 1024

// startSummary renders each predecessor's contribution for the creation log.
func startSummary(parents []gitworktree.PredecessorStart) (commits []string, outcomes []string) {
	for _, p := range parents {
		commits = append(commits, p.Task+"@"+p.Tip)
		outcomes = append(outcomes, p.Task+":"+p.Outcome)
	}
	return commits, outcomes
}
