package dag

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const cleanupDirtyCause = "worktree_uncommitted_changes"

// SweepTerminalWorktrees runs at host startup. It reads every retained DAG run
// and applies the same terminal-attempt rule used after reconciliation.
func (s *Store) SweepTerminalWorktrees(ctx context.Context) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	rows, err := jobs.ListRetainedStrict(kindDAG)
	if err != nil {
		return err
	}
	deferred := 0
	for _, job := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		run, err := decodeRun(job)
		if err != nil {
			return fmt.Errorf("dag: startup worktree sweep could not read run %s: %w", job.ID, err)
		}
		if err := s.cleanupTerminalRun(ctx, run.RunID); err != nil && !taskAdmissionBusy(err) {
			deferred++
		}
	}
	if deferred > 0 {
		s.log.WarnContext(ctx, "DAG startup worktree sweep deferred", "module", "dag", "runs_with_deferred_cleanup", deferred,
			"effect", "later reconciliation retries terminal worktree cleanup")
	}
	return nil
}

func (s *Store) cleanupTerminalRun(ctx context.Context, runID seam.OpaqueID) error {
	release, err := s.tryRunAdmission(ctx, runID, true)
	if err != nil {
		if taskAdmissionBusy(err) {
			s.scheduleTerminalCleanupRetry(runID)
		}
		return err
	}
	defer release()
	run, err := s.copyRun(runID)
	if err != nil {
		return err
	}
	var cleanupErrors []error
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if !terminalAttempt(attempt.State) || attempt.Worktree == nil || attempt.AdmissionPending != nil {
				continue
			}
			wt := attempt.Worktree
			if wt.State == "removed" || wt.State == "retained_dirty" {
				continue
			}
			if wt.State == "empty" {
				// The task-end offer already removed this empty checkout and
				// recorded its branch disposition.
				continue
			}
			// An offered proposal can still request feedback against this exact
			// checkout. Review's accepted landing removes it after merging.
			if attempt.State == "completed" && (wt.State == "active" || wt.State == "offered" || wt.State == "offer_failed") {
				continue
			}
			if err := s.cleanupAttemptWorktree(ctx, run, task, attempt); err != nil {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("task %s attempt %s: %w", task.ID, attempt.ID, err))
			}
		}
	}
	combined := errors.Join(cleanupErrors...)
	if combined != nil {
		s.scheduleTerminalCleanupRetry(runID)
	}
	return combined
}

func (s *Store) cleanupAttemptWorktree(ctx context.Context, run *runDoc, task *taskDoc, attempt *attemptDoc) error {
	wt := attempt.Worktree
	if err := validateCleanupTarget(s.homes.Files.Root(), run, wt); err != nil {
		return err
	}
	count, err := gitworktree.UncommittedPathCount(ctx, s.log, wt.Path)
	if err != nil {
		return err
	}
	if count > 0 {
		record := &seam.DAGWorktreeCleanupRecord{RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID, Path: wt.Path,
			Cause: cleanupDirtyCause, UncommittedPaths: count, RecordedAt: now()}
		if err := s.mutate(run.RunID, func(r *runDoc) error {
			t, a := r.attempt(attempt.ID)
			if t == nil || t.ID != task.ID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != wt.Path {
				return errNoChange
			}
			a.Worktree.State, a.Worktree.Cleanup, a.Worktree.Error = "retained_dirty", record, ""
			r.appendLog("worktree_cleanup_retained", string(t.ID), string(a.ID), cleanupDirtyCause, "")
			r.touch()
			return nil
		}); err != nil && !errors.Is(err, errNoChange) {
			return err
		}
		s.log.InfoContext(ctx, "DAG terminal worktree retained with uncommitted changes", "module", "dag", "receipt", true,
			"run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path,
			"cause_type", cleanupDirtyCause, "uncommitted_paths", count)
		return nil
	}
	remove := s.removeWorktree
	if remove == nil {
		remove = gitworktree.Remove
	}
	var removeErr error
	for try := 1; try <= 3; try++ {
		removeErr = remove(ctx, s.log, run.WorktreeBase.Repo, wt.Path)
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

func validateCleanupTarget(dataRoot string, run *runDoc, wt *worktreeDoc) error {
	if run == nil || run.WorktreeBase == nil || wt == nil || wt.Path == "" || wt.Branch == "" {
		return errors.New("worktree_cleanup_identity_missing")
	}
	root, err := gitworktree.RootFor(dataRoot)
	if err != nil {
		return err
	}
	runDir := filepath.Join(root, string(run.RunID))
	path, err := filepath.Abs(wt.Path)
	if err != nil || filepath.Clean(filepath.Dir(path)) != filepath.Clean(runDir) {
		return errors.New("worktree_cleanup_path_outside_run")
	}
	if !strings.HasPrefix(wt.Branch, "gormlin/"+string(run.RunID)+"/") {
		return errors.New("worktree_cleanup_branch_outside_run")
	}
	return nil
}

// CleanupReleasedWorktree is called after review releases a proposal's folder
// (rejection or a landed merge). It records retryable cleanup before trying,
// so a busy run or host shutdown leaves startup/reconciliation a durable target.
func (s *Store) CleanupReleasedWorktree(ctx context.Context, runID, taskID, attemptID, proposalID seam.OpaqueID, origin seam.WorktreeOrigin) error {
	run, err := s.copyRun(runID)
	if err != nil {
		return err
	}
	task := run.task(taskID)
	attemptTask, attempt := run.attempt(attemptID)
	if task == nil || attemptTask != task || attempt == nil || !terminalAttempt(attempt.State) || attempt.Worktree == nil {
		return errors.New("worktree_cleanup_release_identity_invalid")
	}
	wt := attempt.Worktree
	if wt.ProposalID != proposalID || wt.Path != origin.Path || wt.Branch != origin.Branch || run.WorktreeBase == nil || run.WorktreeBase.Repo != origin.Repo {
		return errors.New("worktree_cleanup_release_origin_changed")
	}
	if wt.State == "removed" || wt.State == "retained_dirty" || wt.State == "empty" {
		return nil
	}
	if wt.State != "offered" && wt.State != "offer_failed" && wt.State != "cleanup_pending" {
		return errors.New("worktree_cleanup_release_not_offered")
	}
	if wt.State != "cleanup_pending" {
		if err = s.mutate(runID, func(r *runDoc) error {
			t, a := r.attempt(attemptID)
			if t == nil || t.ID != taskID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil ||
				a.Worktree.Path != origin.Path || a.Worktree.Branch != origin.Branch || a.Worktree.ProposalID != proposalID {
				return errors.New("worktree_cleanup_release_identity_changed")
			}
			a.Worktree.State = "cleanup_pending"
			a.Worktree.Error = ""
			r.appendLog("worktree_cleanup_released", string(taskID), string(attemptID), "review_no_longer_needs_checkout", "")
			r.touch()
			return nil
		}); err != nil {
			return err
		}
		s.log.InfoContext(ctx, "DAG released proposal worktree queued for cleanup", "module", "dag", "receipt", true,
			"run_id", runID, "task_id", taskID, "attempt_id", attemptID, "proposal_id", proposalID, "path", origin.Path)
	}
	if err = s.cleanupTerminalRun(ctx, runID); taskAdmissionBusy(err) {
		s.log.InfoContext(ctx, "DAG released proposal worktree cleanup deferred", "module", "dag", "run_id", runID,
			"task_id", taskID, "attempt_id", attemptID, "path", origin.Path, "cause", "run_admission_busy")
		s.scheduleTerminalCleanupRetry(runID)
		return nil
	}
	return err
}

func (s *Store) recordCleanupFailure(ctx context.Context, runID, taskID, attemptID seam.OpaqueID, path string, cause error) error {
	if err := s.mutate(runID, func(r *runDoc) error {
		t, a := r.attempt(attemptID)
		if t == nil || t.ID != taskID || a == nil || !terminalAttempt(a.State) || a.Worktree == nil || a.Worktree.Path != path {
			return errNoChange
		}
		changed := false
		if a.Worktree.State != "cleanup_pending" {
			a.Worktree.State = "cleanup_pending"
			r.appendLog("worktree_cleanup_pending", string(taskID), string(attemptID), "worktree_remove_failed", "")
			changed = true
		}
		if a.Worktree.Error != cause.Error() {
			a.Worktree.Error = cause.Error()
			changed = true
		}
		if changed {
			r.touch()
		}
		return nil
	}); err != nil && !errors.Is(err, errNoChange) {
		return err
	}
	s.cleanupMu.Lock()
	if s.cleanupWarned == nil {
		s.cleanupWarned = make(map[string]bool)
	}
	first := !s.cleanupWarned[path]
	s.cleanupWarned[path] = true
	s.cleanupMu.Unlock()
	if first {
		s.log.WarnContext(ctx, "DAG terminal worktree removal keeps failing", "module", "dag", "run_id", runID,
			"task_id", taskID, "attempt_id", attemptID, "path", path, "tries", 3, "cause", cause.Error(),
			"effect", "worktree retained; a host retry, startup sweep, or reconcile retries")
	}
	s.scheduleTerminalCleanupRetry(runID)
	return nil
}

func (s *Store) cleanupWarnedDelete(path string) {
	s.cleanupMu.Lock()
	delete(s.cleanupWarned, path)
	s.cleanupMu.Unlock()
}
