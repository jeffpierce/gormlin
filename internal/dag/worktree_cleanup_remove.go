package dag

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) cleanupAttemptWorktree(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc, warnedPaths, residuals map[string]bool) error {
	wt := attempt.Worktree
	if err := validateCleanupTarget(s.homes.Files.Root(), run, wt); err != nil {
		return err
	}
	registration, registered, err := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
	if err != nil {
		return err
	}
	if !registered {
		if err := noteUnregisteredResidual(wt.Path, residuals); err != nil {
			return err
		}
		return nil
	}
	if registration.Branch != wt.Branch {
		s.log.InfoContext(ctx, "DAG startup kept worktree identity mismatch", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "recorded_branch", wt.Branch, "registered_branch", registration.Branch, "cause", "registered_branch_changed")
		return nil
	}
	outTries, outErr := 0, error(nil)
	for try := 1; try <= 3; try++ {
		registration, stillRegistered, checkErr := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		if checkErr != nil {
			return checkErr
		}
		if !stillRegistered {
			return noteUnregisteredResidual(wt.Path, residuals)
		}
		if registration.Branch != wt.Branch {
			s.log.InfoContext(ctx, "DAG startup kept worktree identity changed during output cleanup", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "recorded_branch", wt.Branch, "registered_branch", registration.Branch, "cause", "registered_branch_changed")
			return nil
		}
		outTries = try
		outErr = gitworktree.RemoveUntrackedOutput(ctx, s.log, wt.Path)
		if outErr == nil || try == 3 {
			break
		}
		if !waitRemovalRetry(ctx, try) {
			outErr = ctx.Err()
			break
		}
	}
	count, err := gitworktree.UncommittedPathCount(ctx, s.log, wt.Path)
	if err != nil {
		return err
	}
	if count > 0 {
		return s.retainDirtyCleanup(ctx, run, task, attempt, count)
	}
	if outErr != nil {
		if outTries < 3 {
			return outErr
		}
		return s.warnRemoval(run, task, attempt, warnedPaths, outTries, "out/ cleanup failed after three attempts", outErr)
	}
	remove := s.removeWorktree
	if remove == nil {
		remove = gitworktree.Remove
	}
	var removeErr error
	for try := 1; try <= 3; try++ {
		registration, stillRegistered, checkErr := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		if checkErr != nil {
			return checkErr
		}
		if !stillRegistered {
			if err := noteUnregisteredResidual(wt.Path, residuals); err != nil {
				return err
			}
			return nil
		}
		if registration.Branch != wt.Branch {
			s.log.InfoContext(ctx, "DAG startup kept worktree identity changed during removal", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "recorded_branch", wt.Branch, "registered_branch", registration.Branch, "cause", "registered_branch_changed")
			return nil
		}
		removeErr = remove(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		if removeErr == nil {
			break
		}
		registration, stillRegistered, checkErr = gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		if checkErr != nil {
			return checkErr
		}
		if !stillRegistered {
			if err := noteUnregisteredResidual(wt.Path, residuals); err != nil {
				return err
			}
			if residuals[wt.Path] {
				return s.warnRemoval(run, task, attempt, warnedPaths, try, "unregistered after failed removal; left for operator", removeErr)
			}
			return nil
		}
		if registration.Branch != wt.Branch {
			s.log.InfoContext(ctx, "DAG startup kept worktree identity changed during removal", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "recorded_branch", wt.Branch, "registered_branch", registration.Branch, "cause", "registered_branch_changed")
			return nil
		}
		if try < 3 && !waitRemovalRetry(ctx, try) {
			return ctx.Err()
		}
	}
	if removeErr != nil {
		return s.warnRemoval(run, task, attempt, warnedPaths, 3, "git removal failed after three attempts; registration retained", removeErr)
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

func (s *Store) warnRemoval(run *runDoc, task *taskDoc, attempt *attemptDoc, warnedPaths map[string]bool, tries int, reason string, cause error) error {
	if warnedPaths[attempt.Worktree.Path] {
		return nil
	}
	warnedPaths[attempt.Worktree.Path] = true
	s.log.Warn("DAG startup worktree removal left a path for operator", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", attempt.Worktree.Path, "recorded_branch", attempt.Worktree.Branch, "tries", tries, "cause", reason, "last_error", cause.Error())
	return nil
}

func commandJobUsesWorktree(jobs []seam.CommandJobActivity, path string) bool {
	for _, job := range jobs {
		if job.WorkingDirectory == "" {
			continue
		}
		rel, err := filepath.Rel(path, job.WorkingDirectory)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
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
