package review

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// captureWorktreePublication always captures the whole isolated attempt, not
// merely the tool's requested paths. Its base is the run base, never worker HEAD.
func (s *Store) captureWorktreePublication(ctx context.Context, workspace string, w seam.WorktreeOrigin) (Snapshot, error) {
	root, err := repositoryRoot(ctx, workspace)
	if err != nil {
		return Snapshot{}, err
	}
	target, err := repositoryRoot(ctx, w.Path)
	if err != nil {
		return Snapshot{}, err
	}
	if filepath.Clean(root) != filepath.Clean(target) {
		return Snapshot{}, errors.New("review: publication workspace differs from its task worktree")
	}
	paths, _, err := gitworktree.ChangedPaths(ctx, s.log, w.Path, w.BaseCommit)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot, err := CaptureWorktree(ctx, w.Path, w.BaseCommit, paths)
	if err != nil {
		return Snapshot{}, err
	}
	if err = (Proposal{Snapshot: snapshot, Worktree: &w}).checkWorktreeCurrent(ctx); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

// checkWorktreeCurrent closes both the historical partial-publication hole and
// changes outside an earlier manifest. A stale proposal is never expanded under
// an existing approval: task-end offering publishes a new review instead.
func (p Proposal) checkWorktreeCurrent(ctx context.Context) error {
	if p.Worktree == nil {
		return p.Snapshot.CheckCurrent(ctx)
	}
	if err := p.checkoutRemoved(ctx); err != nil {
		return err
	}
	w, snapshot := p.Worktree, p.Snapshot
	if snapshot.BaseCommit != w.BaseCommit {
		return errors.New("review: worktree proposal omits its run-base history; publish the complete worktree again")
	}
	root, err := repositoryRoot(ctx, w.Path)
	if err != nil {
		return err
	}
	if filepath.Clean(root) != filepath.Clean(snapshot.Repository) {
		return errors.New("review: proposal repository differs from the task worktree")
	}
	ref, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || ref != "refs/heads/"+w.Branch {
		return errors.New("review: task worktree branch changed")
	}
	paths, head, err := gitworktree.ChangedPaths(ctx, nil, root, w.BaseCommit)
	if err != nil {
		return err
	}
	expected := make([]string, 0, len(snapshot.Files))
	for _, file := range snapshot.Files {
		expected = append(expected, file.Path)
	}
	slices.Sort(paths)
	slices.Sort(expected)
	if head != snapshot.landingParent() || !slices.Equal(paths, expected) {
		return fmt.Errorf("review: complete worktree changed since capture; publish a fresh changeset (captured %d files, current %d)", len(expected), len(paths))
	}
	return snapshot.CheckCurrent(ctx)
}
