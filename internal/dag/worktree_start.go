package dag

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

const causeDependencyMergeConflict = "dependency_merge_conflict"

// worktreeStart folds the run base and the current predecessor tips in
// depends_on order, before any attempt or worktree is created.
func (s *Store) worktreeStart(ctx context.Context, run *runDoc, task *taskDoc) (string, []gitworktree.PredecessorStart, error) {
	if task.MergeConflict != nil {
		return s.resolvedWorktreeStart(ctx, run, task)
	}
	return s.freshWorktreeStart(ctx, run, task)
}

func (s *Store) freshWorktreeStart(ctx context.Context, run *runDoc, task *taskDoc) (string, []gitworktree.PredecessorStart, error) {
	log := s.admissionLogger(ctx)
	inputs, preds, err := predecessorStartInputs(run, task)
	if err != nil {
		log.Warn("DAG predecessor start unavailable", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
			"cause", err.Error(), "effect", "no dependent attempt or worktree created")
		return "", nil, err
	}
	if len(preds) == 0 {
		return run.WorktreeBase.Commit, nil, nil
	}
	start, parents, err := gitworktree.ResolveStart(ctx, log, *run.WorktreeBase, preds)
	var conflict *gitworktree.StartConflictError
	if errors.As(err, &conflict) {
		for i, p := range parents {
			inputs[i].Tip = p.Tip
		}
		refusal, err := newMergeConflict(run, task, inputs, conflict, nil)
		if err != nil {
			return "", parents, err
		}
		return "", parents, refusal
	}
	if err != nil {
		log.Warn("DAG predecessor start unavailable", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
			"cause", err.Error(), "effect", "no dependent attempt or worktree created")
	}
	return start, parents, err
}

func predecessorStartInputs(run *runDoc, task *taskDoc) ([]MergeConflictPredecessor, []gitworktree.Predecessor, error) {
	var inputs []MergeConflictPredecessor
	var preds []gitworktree.Predecessor
	seen := map[string]bool{}
	for _, edge := range run.Edges {
		if edge.Child != task.ID || seen[string(edge.Parent)] {
			continue
		}
		seen[string(edge.Parent)] = true
		pt := run.task(edge.Parent)
		if pt == nil {
			return nil, nil, held("dependency_worktree_missing", fmt.Sprintf("Predecessor task %s is missing.", edge.Parent))
		}
		pa := run.currentAttempt(pt)
		if pa == nil || pa.State != "completed" || pa.Worktree == nil || pa.Worktree.Branch == "" {
			return nil, nil, held("dependency_worktree_missing", fmt.Sprintf("Predecessor %s has no completed attempt with a recorded worktree branch.", pt.Key))
		}
		wt := pa.Worktree
		p := gitworktree.Predecessor{Task: pt.Key, Branch: wt.Branch, Path: wt.Path}
		if wt.State == "empty" {
			p.DiscardedTip = wt.start(run)
		}
		preds = append(preds, p)
		inputs = append(inputs, MergeConflictPredecessor{TaskID: pt.ID, AttemptID: pa.ID, Ref: "refs/heads/" + wt.Branch})
	}
	return inputs, preds, nil
}

func conflictHoldText(c *gitworktree.StartConflictError) string {
	text := fmt.Sprintf("%s: predecessor %s at %.12s does not merge into %.12s; conflicting files: %s",
		causeDependencyMergeConflict, c.Task, c.Tip, c.Into, strings.Join(c.Files, ", "))
	return cutText(text, maxConflictHoldText)
}

const maxConflictHoldText = 1024

func startSummary(parents []gitworktree.PredecessorStart) (commits []string, outcomes []string) {
	for _, p := range parents {
		commits = append(commits, p.Task+"@"+p.Tip)
		outcomes = append(outcomes, p.Task+":"+p.Outcome)
	}
	return commits, outcomes
}
