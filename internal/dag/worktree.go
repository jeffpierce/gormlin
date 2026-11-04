package dag

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// provisionWorktree gives one new attempt its own worktree and branch off the
// run's base commit, before the worker's child exists. It returns nil when the
// run has no git workspace to isolate (decided once per run and receipted).
// The worktree lives in the data root's sibling worktree folder
// (gitworktree.RootFor), named for run and task: outside the data root the
// sandbox protects, and never inside the user's checkout.
func (s *Store) provisionWorktree(ctx context.Context, run *runDoc, task *taskDoc, ordinal int) (*worktreeDoc, error) {
	if run.Workspace == nil || run.Workspace.Selection.Path == "" {
		s.log.Info("DAG worktree isolation skipped", "module", "dag", "run_id", run.RunID, "task_id", task.ID, "cause", "run_has_no_workspace_path")
		return nil, nil
	}
	if run.Isolation == "" {
		base, found, err := gitworktree.Inspect(ctx, s.log, run.Workspace.Selection.Path)
		if err != nil {
			return nil, err
		}
		mode := "none"
		if found {
			mode = "worktree"
		}
		if err = s.mutate(run.RunID, func(r *runDoc) error {
			if r.Isolation != "" {
				return errNoChange
			}
			r.Isolation = mode
			if found {
				r.WorktreeBase = &base
			}
			r.touch()
			return nil
		}); err != nil {
			return nil, err
		}
		run.Isolation = mode
		if found {
			run.WorktreeBase = &base
		}
		s.log.Info("DAG worktree isolation decided", "module", "dag", "receipt", true, "run_id", run.RunID, "isolation", mode,
			"workspace", run.Workspace.Selection.Path, "base_ref", base.Ref, "base_commit", base.Commit)
	}
	if run.Isolation != "worktree" || run.WorktreeBase == nil {
		return nil, nil
	}
	root, err := gitworktree.RootFor(s.homes.Files.Root())
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%.8s-a%d", unsafeName.ReplaceAllString(task.Key, "_"), task.ID, ordinal)
	path := filepath.Join(root, string(run.RunID), name)
	branch := fmt.Sprintf("gormlin/%s/%s", run.RunID, name)
	wt, err := gitworktree.Create(ctx, s.log, *run.WorktreeBase, path, branch)
	if err != nil {
		return nil, err
	}
	s.log.Info("DAG worktree created", "module", "dag", "receipt", true, "run_id", run.RunID, "task_id", task.ID, "attempt_ordinal", ordinal,
		"branch", wt.Branch, "path", wt.Path, "path_length", gitworktree.PathLength(wt.Path), "worktrees_root", root, "base_commit", run.WorktreeBase.Commit)
	return &worktreeDoc{Path: wt.Path, Branch: wt.Branch, State: "active"}, nil
}

// discardWorktree removes a worktree whose admission failed before any worker
// ran in it, together with its empty branch, so the attempt can be admitted again.
func (s *Store) discardWorktree(ctx context.Context, run *runDoc, wt *worktreeDoc, cause error) {
	if wt == nil {
		return
	}
	err := gitworktree.Discard(ctx, s.log, run.WorktreeBase.Repo, wt.Path, wt.Branch, run.WorktreeBase.Commit)
	if err != nil {
		s.log.Warn("DAG worktree discard failed after failed admission", "module", "dag", "run_id", run.RunID, "branch", wt.Branch, "path", wt.Path,
			"admission_cause", cause.Error(), "discard_error", err, "effect", "worktree and branch left on disk")
		return
	}
	s.log.Info("DAG worktree discarded after failed admission", "module", "dag", "run_id", run.RunID, "branch", wt.Branch, "path", wt.Path,
		"admission_cause", cause.Error(), "receipt", true)
}

// WorktreeOf reports the worktree an attempt edits in, or nil when it has none.
func (s *Store) WorktreeOf(runID, taskID, attemptID seam.OpaqueID) (*seam.WorktreeOrigin, error) {
	var out *seam.WorktreeOrigin
	err := s.read(runID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		if a == nil || a.Worktree == nil {
			return nil
		}
		if r.WorktreeBase == nil {
			return invalid("worktree_base", "A worktree attempt has no recorded run base.")
		}
		out = &seam.WorktreeOrigin{Repo: r.WorktreeBase.Repo, BaseRef: r.WorktreeBase.Ref, BaseCommit: r.WorktreeBase.Commit, Path: a.Worktree.Path, Branch: a.Worktree.Branch}
		return nil
	})
	return out, err
}
