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
		return err
	}
	// Only now is the folder known to be the recorded linked checkout, so only
	// now is it read. Anything git counts as uncommitted keeps it, untouched.
	if held, err := s.keepWorkHeld(ctx, run, task, attempt); err != nil || held {
		return err
	}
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
		if try > 1 {
			// Work written while an earlier attempt was failing still keeps the folder.
			if held, err := s.keepWorkHeld(ctx, run, task, attempt); err != nil || held {
				return err
			}
		}
		// git itself refuses a checkout with untracked or modified files; ignored
		// files it would delete are what keepWorkHeld has just ruled out.
		removeErr = remove(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		if removeErr == nil {
			break
		}
		verdict, err = s.checkRegistration(ctx, run, task, attempt, st, "after_failed_removal")
		if err != nil {
			return err
		}
		if verdict == registrationGone {
			if st.residuals[wt.Path] {
				return s.warnRemoval(run, task, attempt, st, try, "unregistered after failed removal; left for operator", removeErr)
			}
			return nil
		}
		if verdict != registrationExact {
			return nil
		}
		if try < 3 && !waitRemovalRetry(ctx, try) {
			return ctx.Err()
		}
	}
	if removeErr != nil {
		return s.warnRemoval(run, task, attempt, st, 3, "git removal failed after three attempts; registration retained", removeErr)
	}
	if err := s.mutate(run.RunID, func(r *runDoc) error {
		t, a := r.attempt(attempt.ID)
		if t == nil || t.ID != task.ID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != wt.Path {
			return errNoChange
		}
		a.Worktree.State, a.Worktree.Cleanup, a.Worktree.Error = "removed", nil, ""
		r.appendLog("worktree_removed", string(t.ID), string(a.ID), "terminal_attempt", "")
		r.touch()
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	s.log.InfoContext(ctx, "DAG terminal worktree removed", "module", "dag", "receipt", true,
		"run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path)
	return nil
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

func (s *Store) warnRemoval(run *runDoc, task *taskDoc, attempt *attemptDoc, st *sweepState, tries int, reason string, cause error) error {
	if st.warned[attempt.Worktree.Path] {
		return nil
	}
	st.warned[attempt.Worktree.Path] = true
	s.log.Warn("DAG startup worktree removal left a path for operator", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", attempt.Worktree.Path, "recorded_branch", attempt.Worktree.Branch, "tries", tries, "cause", reason, "last_error", cause.Error())
	return nil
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
