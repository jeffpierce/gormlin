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
		return s.selectReviewRetryStart(ctx, run, task, run.WorktreeBase.Commit, nil)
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
	if err != nil {
		return start, parents, err
	}
	return s.selectReviewRetryStart(ctx, run, task, start, parents)
}

func (s *Store) selectReviewRetryStart(ctx context.Context, run *runDoc, task *taskDoc, computed string, parents []gitworktree.PredecessorStart) (string, []gitworktree.PredecessorStart, error) {
	previous, err := s.reviewRetryPreviousTip(ctx, run, task)
	if err != nil {
		s.admissionLogger(ctx).Warn("DAG review retry start tip unavailable", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "cause", diagnosticCause(err), "effect", "computed start retained")
	}
	choice := "computed_start"
	start := computed
	if previous != "" {
		ancestor, checkErr := gitworktree.IsAncestor(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, computed, previous)
		if checkErr != nil {
			s.admissionLogger(ctx).Warn("DAG review retry ancestry unavailable", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "previous_tip", previous, "computed_start", computed, "cause", diagnosticCause(checkErr), "effect", "computed start retained")
		} else if ancestor {
			start, choice = previous, "previous_tip"
		}
	}
	s.admissionLogger(ctx).Info("DAG worktree start selected", "module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID,
		"choice", choice, "computed_start", computed, "previous_tip", previous, "start_commit", start, "parent_count", len(parents))
	return start, parents, nil
}

func (s *Store) reviewRetryPreviousTip(ctx context.Context, run *runDoc, task *taskDoc) (string, error) {
	if task == nil || task.Pending == nil || len(task.Attempts) == 0 || run.WorktreeBase == nil {
		return "", nil
	}
	for i := len(task.Attempts) - 1; i >= 0; i-- {
		prior := task.Attempts[i]
		if prior.State != "completed" || prior.Worktree == nil || prior.Worktree.Branch == "" {
			continue
		}
		tip, err := gitworktree.BranchTip(ctx, s.admissionLogger(ctx), run.WorktreeBase.Repo, prior.Worktree.Branch)
		if err != nil {
			return "", err
		}
		// An attempt that finished with no changes has its worktree and branch
		// discarded at offer time (worktree_offer.go), so BranchTip reports ""
		// for it. That is no continuity at all: keep looking at the earlier
		// attempts, or a third attempt starts at the run base and loses the
		// first attempt's committed work (Sol, round-2 review of gormlin_bugs:398,
		// TestIndependent398DiscardedRetry).
		if tip == "" {
			s.admissionLogger(ctx).Info("DAG review retry skipped an attempt with no branch", "module", "dag", "run_id", run.RunID, "task_id", task.ID,
				"attempt_id", prior.ID, "branch", prior.Worktree.Branch, "effect", "earlier attempts searched")
			continue
		}
		// A retry with no new commit still carries the committed tip it started
		// from. Only the run base is empty continuity.
		if tip != run.WorktreeBase.Commit {
			return tip, nil
		}
	}
	return "", nil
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
