package dag

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type registrationVerdict int

const (
	registrationExact registrationVerdict = iota
	registrationGone
	registrationKept
)

// checkRegistration proves, immediately before a step that changes the folder,
// that the recorded path is a LINKED checkout git has registered on exactly the
// recorded branch and that the folder's own .git points back at that
// registration. Anything else is kept (and logged); an unregistered folder is
// noted as a residual and never touched.
func (s *Store) checkRegistration(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState, phase string) (registrationVerdict, error) {
	wt := attempt.Worktree
	kept := func(cause string, extra ...any) registrationVerdict {
		fields := append([]any{"module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "recorded_branch", wt.Branch, "phase", phase, "cause", cause}, extra...)
		s.log.InfoContext(ctx, "DAG startup kept worktree whose registration is not exactly the recorded one", fields...)
		return registrationKept
	}
	registration, registered, err := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "worktree_primary_checkout" {
		return kept("path_is_primary_checkout"), nil
	}
	if err != nil {
		return registrationKept, err
	}
	if !registered {
		return registrationGone, noteUnregisteredResidual(wt.Path, st.residuals)
	}
	if registration.Branch != wt.Branch {
		return kept("registered_branch_changed", "registered_branch", registration.Branch), nil
	}
	owned, reason, err := gitworktree.OwnsLinkedCheckout(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
	if err != nil {
		return registrationKept, err
	}
	if !owned {
		return kept("git_pointer_mismatch:" + reason), nil
	}
	return registrationExact, nil
}

func (s *Store) cleanupAttemptWorktree(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState) error {
	wt := attempt.Worktree
	if err := validateCleanupTarget(s.homes.Files.Root(), run, wt); err != nil {
		return err
	}
	if verdict, err := s.checkRegistration(ctx, run, task, attempt, st, "before_status"); err != nil || verdict != registrationExact {
		if err == nil && verdict == registrationGone && wt.State == "cleanup_pending" {
			return s.finishStuckLeftover(ctx, run, task, attempt, st) // git dropped it mid-delete on an earlier pass
		}
		return err
	}
	// Only now is the folder known to be the recorded linked checkout, so only
	// now is it read. Uncommitted work other than reproducible out/ keeps it, untouched.
	// A removal that stopped part way (killed, git's timeout) leaves only
	// deleted tracked files; that is not work, and only --force finishes it.
	halfDeleted := false
	if wt.State == "cleanup_pending" {
		halfDeleted, _ = gitworktree.OnlyDeletions(ctx, s.log, wt.Path)
	}
	var bytes int64
	if halfDeleted {
		bytes, _, _ = gitworktree.MeasureCheckout(ctx, wt.Path)
	} else {
		held, measured, err := s.workHeld(ctx, run, task, attempt, st)
		if err != nil || held {
			return err
		}
		bytes = measured
	}
	// Shutdown must not stop git in the middle of deleting a checkout.
	removeCtx := context.WithoutCancel(ctx)
	remove := s.removeWorktree
	if remove == nil {
		remove = gitworktree.Remove
	}
	var removeErr error
	for try := 1; try <= 3; try++ {
		verdict, err := s.checkRegistration(ctx, run, task, attempt, st, "before_removal")
		if err != nil || verdict != registrationExact {
			return err
		}
		if try > 1 && !halfDeleted {
			// Work written while an earlier attempt was failing still keeps the folder.
			if held, _, err := s.workHeld(ctx, run, task, attempt, st); err != nil || held {
				return err
			}
		}
		// Git itself refuses a checkout with untracked or modified files. Only
		// retire the untracked out/ leaves, after the registration and dirty
		// checks and still under the command/run-removal fence.
		if !st.beginRemoval() {
			if removeErr != nil {
				return s.recordStuck(ctx, run, task, attempt, st, removeErr)
			}
			return nil
		}
		if halfDeleted {
			removeErr = gitworktree.RemoveHalfDeleted(removeCtx, s.log, run.WorktreeBase.Repo, wt.Path)
		} else {
			removeErr = nil
			if st.isAged(run) && settledRun(run) {
				removeErr = gitworktree.RemoveWorktreeBuildOutput(removeCtx, s.log, wt.Path)
			}
			if removeErr == nil {
				removeErr = remove(removeCtx, s.log, run.WorktreeBase.Repo, wt.Path)
			}
		}
		if removeErr == nil {
			break
		}
		verdict, err = s.checkRegistration(ctx, run, task, attempt, st, "after_failed_removal")
		if err != nil {
			return err
		}
		if verdict == registrationGone {
			if st.residuals[wt.Path] {
				delete(st.residuals, wt.Path)
				return s.recordStuck(ctx, run, task, attempt, st, removeErr)
			}
			return s.markRemoved(ctx, run, task, attempt, st, bytes)
		}
		if verdict != registrationExact {
			return nil
		}
		if only, _ := gitworktree.OnlyDeletions(ctx, s.log, wt.Path); only {
			halfDeleted = true // git stopped part way through a checkout proven clean above
		}
		if try < 3 && !st.removalLimitHit() && !waitRemovalRetry(ctx, try) {
			return ctx.Err()
		}
	}
	if removeErr != nil {
		return s.recordStuck(ctx, run, task, attempt, st, removeErr)
	}
	return s.markRemoved(ctx, run, task, attempt, st, bytes)
}

func noteUnregisteredResidual(path string, residuals map[string]bool) error {
	if _, err := os.Stat(path); err == nil {
		residuals[path] = true
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func waitRemovalRetry(ctx context.Context, try int) bool {
	timer := time.NewTimer(time.Duration(try*100) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// keepWorkHeld retains the checkout, and reports held, when it contains anything
// removal would destroy that is not known build output: modified, added or
// untracked paths git status shows, or ignored paths outside the reproducible
// set (git status hides those and `git worktree remove` deletes them).
func (s *Store) keepWorkHeld(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc) (bool, error) {
	path := attempt.Worktree.Path
	count, err := gitworktree.UncommittedPathCount(ctx, s.log, path)
	if err != nil {
		return false, err
	}
	if count > 0 {
		return true, s.retainCleanup(ctx, run, task, attempt, cleanupDirtyCause, count, "DAG terminal worktree retained with uncommitted changes")
	}
	// An edit to a file with git's assume-unchanged or skip-worktree bit shows as
	// a clean status; removal would still delete it.
	hidden, err := gitworktree.HiddenTrackedPaths(ctx, s.log, path)
	if err != nil {
		return false, err
	}
	if len(hidden) > 0 {
		return true, s.retainCleanup(ctx, run, task, attempt, cleanupHiddenCause, len(hidden), "DAG terminal worktree retained with tracked files git is told not to look at", "first_hidden_path", hidden[0])
	}
	ignored, err := gitworktree.IgnoredPaths(ctx, s.log, path)
	if err != nil {
		return false, err
	}
	var own []string
	for _, p := range ignored {
		if !gitworktree.ReproducibleIgnored(p) {
			own = append(own, p)
			continue
		}
		// Even "build output" is not removed if an independent repository or git
		// directory lives in it: deleting it would take the repository with it.
		nested, err := gitworktree.NestedRepository(ctx, path, p)
		if err != nil {
			return false, err
		}
		if nested != "" {
			return true, s.retainCleanup(ctx, run, task, attempt, cleanupNestedRepoCause, 1, "DAG terminal worktree retained with a nested repository inside ignored build output", "nested_git_path", nested)
		}
	}
	if len(own) == 0 {
		return false, nil
	}
	return true, s.retainCleanup(ctx, run, task, attempt, cleanupIgnoredCause, len(own), "DAG terminal worktree retained with ignored files that are not build output", "first_ignored_path", own[0])
}

func (s *Store) retainCleanup(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, cause string, count int, message string, extra ...any) error {
	record := &seam.DAGWorktreeCleanupRecord{RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID, Path: attempt.Worktree.Path,
		Cause: cause, UncommittedPaths: count, RecordedAt: now()}
	if err := s.mutate(run.RunID, func(r *runDoc) error {
		t, a := r.attempt(attempt.ID)
		if t == nil || t.ID != task.ID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != attempt.Worktree.Path {
			return errNoChange
		}
		a.Worktree.State, a.Worktree.Cleanup, a.Worktree.Error = "retained_dirty", record, ""
		r.appendLog("worktree_cleanup_retained", string(t.ID), string(a.ID), cause, "")
		r.touch()
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	s.log.InfoContext(ctx, message, append([]any{"module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID,
		"attempt_id", attempt.ID, "path", attempt.Worktree.Path, "cause_type", cause, "uncommitted_paths", count}, extra...)...)
	return nil
}
