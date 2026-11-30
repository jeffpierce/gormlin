package dag

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const cleanupDirtyCause = "worktree_uncommitted_changes"

// SweepTerminalWorktrees runs after review load and is the only automatic
// cleanup entry point.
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
	seen := 0
	warnedPaths := map[string]bool{}
	residuals := map[string]bool{}
	for _, job := range rows {
		seen++
		if err := ctx.Err(); err != nil {
			return err
		}
		run, err := decodeRun(job)
		if err != nil {
			return fmt.Errorf("dag: startup worktree sweep could not read run %s: %w", job.ID, err)
		}
		if !terminalRunForCleanup(run) {
			continue
		}
		// A crash may have left a completed attempt's offer at "active". Finish
		// the snapshot/offer before cleanup can remove the folder it reads.
		if err := s.offerFinishedWorktrees(ctx, run.RunID); err != nil {
			deferred++
			s.log.InfoContext(ctx, "DAG startup worktree offer deferred", "module", "dag", "run_id", run.RunID, "cause", err.Error())
			continue
		}
		if err := s.cleanupTerminalRunWith(ctx, run.RunID, warnedPaths, residuals); err != nil {
			deferred++
			s.log.InfoContext(ctx, "DAG startup worktree cleanup deferred", "module", "dag", "run_id", run.RunID, "cause", err.Error())
		}
	}
	if len(residuals) > 0 {
		paths := make([]string, 0, len(residuals))
		for path := range residuals {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		s.log.InfoContext(ctx, "DAG startup found unregistered worktree residuals", "module", "dag", "count", len(paths), "paths", paths, "cause", "not_removed_without_exact_git_registration")
	}
	if deferred > 0 {
		s.log.InfoContext(ctx, "DAG startup worktree sweep deferred", "module", "dag", "runs_with_deferred_cleanup", deferred,
			"effect", "cleanup will be retried at the next host startup")
	}
	s.log.InfoContext(ctx, "DAG startup worktree sweep complete", "module", "dag", "runs_seen", seen, "runs_with_deferred_cleanup", deferred)
	return nil
}

func (s *Store) cleanupTerminalRun(ctx context.Context, runID seam.OpaqueID) error {
	return s.cleanupTerminalRunWith(ctx, runID, map[string]bool{}, map[string]bool{})
}

func (s *Store) cleanupTerminalRunWith(ctx context.Context, runID seam.OpaqueID, warnedPaths, residuals map[string]bool) error {
	run, err := s.copyRun(runID)
	if err != nil {
		return err
	}
	if !terminalRunForCleanup(run) {
		return nil
	}
	var cleanupErrors []error
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if !terminalAttempt(attempt.State) || attempt.Worktree == nil || attempt.AdmissionPending != nil {
				continue
			}
			if activeHold(run, attempt.ID) {
				s.log.InfoContext(ctx, "DAG startup kept worktree while task hold is active", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", attempt.Worktree.Path, "cause", "active_task_hold")
				continue
			}
			if !terminalTaskForCleanup(task) {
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
			if s.commandJobActivity == nil {
				s.log.InfoContext(ctx, "DAG startup kept worktree because command-job activity is unavailable", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "cause", "command_job_activity_unavailable")
				continue
			}
			{
				snapshot, activityErr := s.commandJobActivity.ReadActiveCommandJobs(ctx)
				if activityErr != nil || !snapshot.Available {
					if activityErr == nil {
						activityErr = errors.New("command_job_activity_unavailable")
					}
					cleanupErrors = append(cleanupErrors, activityErr)
					continue
				}
				if commandJobUsesWorktree(snapshot.Jobs, wt.Path) {
					s.log.InfoContext(ctx, "DAG startup kept worktree used by active command job", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "cause", "active_command_job_uses_worktree")
					continue
				}
			}
			if s.worktreeCleanupReview == nil {
				cleanupErrors = append(cleanupErrors, errors.New("review_cleanup_gate_unavailable"))
				continue
			}
			released, gateErr := s.worktreeCleanupReview.CanCleanupWorktree(ctx, run.RunID, task.ID, attempt.ID, "", run.Principal)
			if gateErr != nil || !released {
				if gateErr != nil {
					cleanupErrors = append(cleanupErrors, gateErr)
				}
				if !released {
					s.log.InfoContext(ctx, "DAG startup kept worktree for unreleased review proposal", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "attempt_id", attempt.ID, "path", wt.Path, "cause", "review_proposal_unreleased")
				}
				continue
			}
			if err := s.cleanupAttemptWorktree(ctx, run, task, attempt, warnedPaths, residuals); err != nil {
				cleanupErrors = append(cleanupErrors, fmt.Errorf("task %s attempt %s: %w", task.ID, attempt.ID, err))
			}
		}
	}
	combined := errors.Join(cleanupErrors...)
	return combined
}

func terminalRunForCleanup(run *runDoc) bool {
	if run == nil || len(run.Tasks) == 0 || (run.State != "completed" && run.State != "failed" && run.State != "cancelled") {
		return false
	}
	for _, task := range run.Tasks {
		if !terminalTaskForCleanup(task) {
			return false
		}
	}
	return true
}

func terminalTaskForCleanup(task *taskDoc) bool {
	return task != nil && (task.State == "completed" || task.State == "failed" || task.State == "cancelled") && task.Pending == nil && task.QueuedRetry == nil && task.MergeConflict == nil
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
