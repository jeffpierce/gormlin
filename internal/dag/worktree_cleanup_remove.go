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

func (s *Store) cleanupAttemptWorktree(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc) error {
	wt := attempt.Worktree
	if err := validateCleanupTarget(s.homes.Files.Root(), run, wt); err != nil {
		return err
	}
	registration, registered, err := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
	if err != nil {
		return err
	}
	if registered && registration.Branch != wt.Branch {
		return s.retainCleanupIdentityMismatch(ctx, run, task, attempt)
	}
	if !registered {
		owned, proofErr := gitworktree.ResidualOwned(run.WorktreeBase.Repo, wt.Path)
		if errors.Is(proofErr, os.ErrNotExist) && (wt.CleanupStarted || pathMissing(wt.Path)) {
			return s.removeResidualCleanup(ctx, run, task, attempt)
		}
		if proofErr != nil || !owned {
			if proofErr != nil {
				return proofErr
			}
			return s.retainCleanupIdentityMismatch(ctx, run, task, attempt)
		}
		return s.removeResidualCleanup(ctx, run, task, attempt)
	}
	count, err := gitworktree.UncommittedPathCount(ctx, s.log, wt.Path)
	if err != nil {
		return err
	}
	if count > 0 {
		return s.retainDirtyCleanup(ctx, run, task, attempt, count)
	}
	// Git refuses to remove ignored output directories on older checkouts even
	// though the product explicitly excludes top-level out/ from dirty retention.
	if err := gitworktree.RemoveUntrackedOutput(ctx, s.log, wt.Path); err != nil {
		return s.recordCleanupFailure(ctx, run.RunID, task.ID, attempt.ID, wt.Path, err)
	}
	if !wt.CleanupStarted {
		if err := s.mutate(run.RunID, func(r *runDoc) error {
			t, a := r.attempt(attempt.ID)
			if t == nil || t.ID != task.ID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != wt.Path {
				return errNoChange
			}
			a.Worktree.CleanupStarted = true
			r.touch()
			return nil
		}); err != nil && !errors.Is(err, errNoChange) {
			return err
		}
		wt.CleanupStarted = true
	}
	remove := s.removeWorktree
	if remove == nil {
		remove = gitworktree.Remove
	}
	var removeErr error
	for try := 1; try <= 3; try++ {
		if try > 1 {
			_, stillRegistered, checkErr := gitworktree.RegistrationAt(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
			if checkErr != nil {
				removeErr = checkErr
			} else if !stillRegistered {
				owned, proofErr := gitworktree.ResidualOwned(run.WorktreeBase.Repo, wt.Path)
				if errors.Is(proofErr, os.ErrNotExist) && (wt.CleanupStarted || pathMissing(wt.Path)) {
					removeErr = gitworktree.RemoveResidual(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
				} else if proofErr != nil {
					removeErr = proofErr
				} else if owned {
					removeErr = gitworktree.RemoveResidual(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
				} else {
					removeErr = errors.New("worktree_cleanup_registration_disappeared_without_ownership_proof")
				}
			} else {
				removeErr = remove(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
			}
		} else {
			removeErr = remove(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
		}
		if removeErr == nil {
			break
		}
		if try < 3 {
			delay := time.Duration(try*100) * time.Millisecond
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	if removeErr != nil {
		return s.recordCleanupFailure(ctx, run.RunID, task.ID, attempt.ID, wt.Path, removeErr)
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
	s.cleanupWarnedDelete(wt.Path)
	s.log.InfoContext(ctx, "DAG terminal worktree removed", "module", "dag", "receipt", true,
		"run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path)
	return nil
}

func pathMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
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

func (s *Store) retainCleanupIdentityMismatch(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc) error {
	return s.retainCleanup(ctx, run, task, attempt, "worktree_registration_mismatch", 0, "DAG terminal worktree retained because Git ownership changed")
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

func (s *Store) removeResidualCleanup(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc) error {
	var removeErr error
	for i := 0; i < 3; i++ {
		removeErr = gitworktree.RemoveResidual(ctx, s.log, run.WorktreeBase.Repo, attempt.Worktree.Path)
		if removeErr == nil {
			break
		}
		if i < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i+1) * 100 * time.Millisecond):
			}
		}
	}
	if removeErr != nil {
		return s.recordCleanupFailure(ctx, run.RunID, task.ID, attempt.ID, attempt.Worktree.Path, removeErr)
	}
	return s.markWorktreeRemoved(ctx, run.RunID, task.ID, attempt.ID, attempt.Worktree.Path)
}

func (s *Store) markWorktreeRemoved(ctx context.Context, runID, taskID, attemptID seam.OpaqueID, path string) error {
	if err := s.mutate(runID, func(r *runDoc) error {
		t, a := r.attempt(attemptID)
		if t == nil || t.ID != taskID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != path {
			return errNoChange
		}
		a.Worktree.State, a.Worktree.Cleanup, a.Worktree.Error = "removed", nil, ""
		r.appendLog("worktree_removed", string(t.ID), string(a.ID), "terminal_attempt", "")
		r.touch()
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	s.cleanupWarnedDelete(path)
	s.log.InfoContext(ctx, "DAG terminal worktree removed", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID, "attempt_id", attemptID, "path", path)
	return nil
}
