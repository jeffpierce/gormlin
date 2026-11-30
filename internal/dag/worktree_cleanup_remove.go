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
	count, err := gitworktree.UncommittedPathCount(ctx, s.log, wt.Path)
	if err != nil {
		return err
	}
	if count > 0 {
		return s.retainDirtyCleanup(ctx, run, task, attempt, count)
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
		// git itself refuses a checkout with untracked or modified files, so a
		// file that appeared since the status read still keeps the folder.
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

func (s *Store) retainDirtyCleanup(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, count int) error {
	return s.retainCleanup(ctx, run, task, attempt, cleanupDirtyCause, count, "DAG terminal worktree retained with uncommitted changes")
}

func (s *Store) retainCleanup(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, cause string, count int, message string) error {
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
	s.log.InfoContext(ctx, message, "module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID,
		"attempt_id", attempt.ID, "path", attempt.Worktree.Path, "cause_type", cause, "uncommitted_paths", count)
	return nil
}
