package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// workHeld decides whether a registered, clean-so-far checkout must stay, and
// measures the bytes its removal would free (no link is followed). A run past
// the age policy keeps a checkout only for work git can see (uncommitted,
// untracked other than reproducible out/, or hidden by assume-unchanged/skip-worktree) or a nested
// repository inside it; ignored files such as node_modules or out/ go with it.
// A younger run keeps the older rule (keepWorkHeld: ignored files other than
// known build output keep it too).
func (s *Store) workHeld(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState) (bool, int64, error) {
	path := attempt.Worktree.Path
	aged := st.isAged(run)
	if !aged {
		if held, err := s.keepWorkHeld(ctx, run, task, attempt); err != nil || held {
			return held, 0, err
		}
	} else {
		count, err := gitworktree.WorktreeCleanupPathCount(ctx, s.log, path)
		if err != nil {
			return false, 0, err
		}
		if count > 0 {
			return true, 0, s.keepAged(ctx, run, task, attempt, st, cleanupDirtyCause, count, "DAG terminal worktree retained with uncommitted changes")
		}
		hidden, err := gitworktree.HiddenTrackedPaths(ctx, s.log, path)
		if err != nil {
			return false, 0, err
		}
		if len(hidden) > 0 {
			return true, 0, s.keepAged(ctx, run, task, attempt, st, cleanupHiddenCause, len(hidden), "DAG terminal worktree retained with tracked files git is told not to look at", "first_hidden_path", hidden[0])
		}
	}
	bytes, nested, err := gitworktree.MeasureCheckout(ctx, path)
	if err != nil {
		return false, 0, err
	}
	if aged && nested != "" {
		return true, bytes, s.keepAged(ctx, run, task, attempt, st, cleanupNestedRepoCause, 1, "DAG terminal worktree retained with a nested repository inside it", "nested_git_path", nested)
	}
	return false, bytes, nil
}

// keepAged records why a checkout past the age policy stays, once: a checkout
// already retained for the same cause is only counted (DEBUG), so a dirty
// checkout does not rewrite its run every pass.
func (s *Store) keepAged(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState, cause string, count int, message string, extra ...any) error {
	wt := attempt.Worktree
	if cause == cleanupNestedRepoCause {
		st.tally.kept["nested_repository"]++
	} else {
		st.tally.keptDirty = append(st.tally.keptDirty, wt.Path)
	}
	if wt.State == "retained_dirty" && wt.Cleanup != nil && wt.Cleanup.Cause == cause {
		s.log.DebugContext(ctx, message, append([]any{"module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID,
			"path", wt.Path, "cause_type", cause, "uncommitted_paths", count, "already_retained", true}, extra...)...)
		return nil
	}
	return s.retainCleanup(ctx, run, task, attempt, cause, count, message, extra...)
}

// markRemoved records a removed checkout (the branch stays) and counts it.
func (s *Store) markRemoved(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState, bytes int64) error {
	wt := attempt.Worktree
	reason := "terminal_attempt"
	if st.isAged(run) {
		reason = "age_policy"
	}
	if err := s.mutate(run.RunID, func(r *runDoc) error {
		t, a := r.attempt(attempt.ID)
		if t == nil || t.ID != task.ID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != wt.Path {
			return errNoChange
		}
		a.Worktree.State, a.Worktree.Cleanup, a.Worktree.Error, a.Worktree.StuckSince = "removed", nil, "", ""
		r.appendLog("worktree_removed", string(t.ID), string(a.ID), reason, "")
		r.touch()
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	t := st.tally
	t.removed++
	t.bytesFreed += bytes
	if t.openReview[attempt.ID] {
		t.removedOpenReview++
	}
	t.repos[run.WorktreeBase.Repo] = true
	t.runDirs[runFolder(wt.Path)] = true
	if wt.StuckSince != "" {
		s.log.InfoContext(ctx, "DAG worktree removal recovered", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID,
			"path", wt.Path, "stuck_since", wt.StuckSince, "branch_kept", wt.Branch)
	}
	s.log.InfoContext(ctx, "DAG terminal worktree removed", "module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID,
		"path", wt.Path, "bytes", bytes, "reason", reason, "open_review", t.openReview[attempt.ID], "branch_kept", wt.Branch)
	return nil
}

// recordStuck keeps a checkout whose removal failed as cleanup_pending with
// the real cause, retried every pass. The first failure is ERROR ("this
// broke", jeff:215); later passes over the same checkout are retries of the
// same operation and say INFO "still stuck since"; a newly stuck one gets its
// own ERROR.
func (s *Store) recordStuck(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState, cause error) error {
	wt := attempt.Worktree
	since, first := wt.StuckSince, wt.StuckSince == ""
	if first {
		since = now()
	}
	st.tally.stuck++
	if err := s.mutate(run.RunID, func(r *runDoc) error {
		t, a := r.attempt(attempt.ID)
		if t == nil || t.ID != task.ID || a == nil || a.Worktree == nil || a.Worktree.Path != wt.Path {
			return errNoChange
		}
		a.Worktree.State, a.Worktree.Error, a.Worktree.StuckSince = "cleanup_pending", cause.Error(), since
		if first {
			r.appendLog("worktree_removal_stuck", string(t.ID), string(a.ID), "removal_failed", "")
		}
		r.touch()
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	fields := []any{"module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path,
		"branch_kept", wt.Branch, "stuck_since", since, "cause", cause.Error()}
	if first {
		s.log.ErrorContext(ctx, "DAG worktree removal failed", append(fields, "effect", "checkout kept as cleanup_pending and retried every pass; its branch is untouched")...)
		return nil
	}
	s.log.InfoContext(ctx, "DAG worktree removal still stuck", fields...)
	return nil
}

// finishStuckLeftover retries a checkout git stopped registering in the middle
// of an earlier, failed removal (git deletes the files before it drops the
// record, and drops the record even when a delete fails). It was clean when
// that removal started, and validateCleanupTarget has proved the path is this
// attempt's folder under the run's worktree folder.
func (s *Store) finishStuckLeftover(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState) error {
	path := attempt.Worktree.Path
	delete(st.residuals, path)
	bytes, _, err := gitworktree.MeasureCheckout(ctx, path)
	if err != nil {
		return s.recordStuck(ctx, run, task, attempt, st, err)
	}
	if !st.beginRemoval() {
		return nil
	}
	if err := gitworktree.RemoveLeftover(ctx, s.log, path); err != nil {
		return s.recordStuck(ctx, run, task, attempt, st, err)
	}
	return s.markRemoved(ctx, run, task, attempt, st, bytes)
}
