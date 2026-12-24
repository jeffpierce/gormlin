package review

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObserveLanding performs no Git/filesystem writes. It distinguishes a branch
// still at the approved base, an exact landed commit, and a conflicting state.
func ObserveLanding(ctx context.Context, proposal Proposal, receipt LandingReceipt) (seam.ReviewRecovery, error) {
	snapshot := proposal.Snapshot
	out := seam.ReviewRecovery{State: "unresolved", Commit: receipt.Commit}
	if err := snapshot.Verify(); err != nil {
		return out, err
	}
	if proposal.Worktree != nil {
		if merged, settled, err := observeMergedWorktree(ctx, proposal, receipt); settled || err != nil {
			return merged, err
		}
	}
	if _, err := repositoryRoot(ctx, snapshot.Repository); err != nil {
		return out, err
	}
	head, err := gitText(ctx, snapshot.Repository, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return out, err
	}
	out.ObservedHead = head
	if receipt.Ref != "" {
		currentRef, err := gitText(ctx, snapshot.Repository, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || currentRef != receipt.Ref {
			out.Reason = "The checked-out branch differs from the retained landing target."
			return out, nil
		}
	}
	if head == snapshot.landingParent() {
		if err := snapshot.CheckCurrent(ctx); err != nil {
			out.Reason = err.Error()
			return out, nil
		}
		out.State, out.Reason = "not_applied", "The branch is at the approved base and the retained working/index preimages still match. A fresh approval can be offered."
		return out, nil
	}
	if receipt.Commit == "" || receipt.Ref == "" {
		out.Reason = "No exact pre-effect commit/ref receipt exists for this changed HEAD."
		return out, nil
	}
	currentRef, err := gitText(ctx, snapshot.Repository, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || currentRef != receipt.Ref || head != receipt.Commit {
		out.Reason = "The current branch or HEAD differs from the retained landing target; no automatic repair is available."
		return out, nil
	}
	if err := verifyLandedCommit(ctx, proposal, receipt.Commit); err != nil {
		out.Reason = err.Error()
		return out, nil
	}
	needsRepair := false
	entries, err := indexEntries(ctx, snapshot.Repository)
	if err != nil {
		return out, err
	}
	staged, err := images(ctx, snapshot.Repository, entries, filePathsOf(snapshot.Files))
	if err != nil {
		return out, err
	}
	for _, file := range snapshot.Files {
		index := staged[file.Path]
		if equalImage(index, file.After) {
			continue
		}
		if !equalImage(index, file.Index) {
			out.Reason = "A proposed path has a newer staged edit: " + file.Path
			return out, nil
		}
		needsRepair = true
	}
	if needsRepair {
		out.State, out.Reason = "index_repair_available", "The exact approved commit is HEAD. Selected index entries still match their retained preimages; they can be synchronized without changing working files or unrelated staged entries."
	} else {
		out.State, out.Reason = "landed", "The exact approved commit and its selected index entries are present."
		if proposal.Worktree != nil {
			out.State, out.Reason = "merge_available", "The approved commit is on the task branch but has not reached the base branch. Resume the approved merge."
		}
	}
	return out, nil
}

func verifyLandedCommit(ctx context.Context, proposal Proposal, commit string) error {
	root, snapshot := proposal.Snapshot.Repository, proposal.Snapshot
	parents, err := gitText(ctx, root, "rev-list", "--parents", "-n", "1", commit)
	if err != nil {
		return err
	}
	fields := strings.Fields(parents)
	if len(fields) != 2 || fields[0] != commit || fields[1] != snapshot.landingParent() {
		return errors.New("review: recorded commit has a different parent")
	}
	// Compared with BaseCommit, not the parent: a worktree landing commit sits on
	// the worker's own commits, and the manifest is everything since base.
	paths, err := gitBytes(ctx, root, "diff-tree", "--no-commit-id", "--no-renames", "--name-only", "-z", "-r", snapshot.BaseCommit, commit)
	if err != nil {
		return err
	}
	var changed []string
	if actual := strings.TrimSuffix(string(paths), "\x00"); actual != "" {
		changed = strings.Split(actual, "\x00")
	}
	expectedChanges := 0
	for _, file := range snapshot.Files {
		if !equalImage(file.Before, file.After) {
			expectedChanges++
		}
	}
	if len(changed) != expectedChanges {
		return errors.New("review: recorded commit contains a different manifest")
	}
	seen := make(map[string]bool, len(changed))
	for _, path := range changed {
		seen[path] = true
	}
	committed, err := committedImages(ctx, root, commit, filePathsOf(snapshot.Files))
	if err != nil {
		return err
	}
	for _, file := range snapshot.Files {
		if !equalImage(file.Before, file.After) && !seen[file.Path] {
			return errors.New("review: recorded commit omits a proposed path")
		}
		if !equalImage(committed[file.Path], file.After) {
			return errors.New("review: recorded commit bytes differ from approval")
		}
	}
	return nil
}

func RepairLandingIndex(ctx context.Context, proposal Proposal, receipt LandingReceipt) (seam.ReviewRecovery, error) {
	root := proposal.Snapshot.Repository
	index, err := gitText(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return seam.ReviewRecovery{}, err
	}
	lock, err := os.OpenFile(index+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return seam.ReviewRecovery{}, err
	}
	owned := true
	defer func() {
		_ = lock.Close()
		if owned {
			_ = os.Remove(index + ".lock")
		}
	}()
	observation, err := ObserveLanding(ctx, proposal, receipt)
	if err != nil {
		return observation, err
	}
	if observation.State == "landed" || observation.State == "merge_available" {
		return observation, nil
	}
	if observation.State != "index_repair_available" {
		return observation, errors.New("review: retained index repair is no longer applicable")
	}
	original, err := readIndex(index)
	if err != nil {
		return observation, err
	}
	dir, err := os.MkdirTemp(filepath.Dir(index), "gormlin-index-repair-")
	if err != nil {
		return observation, err
	}
	defer os.RemoveAll(dir)
	next := filepath.Join(dir, "index")
	if err = os.WriteFile(next, original, 0600); err != nil {
		return observation, err
	}
	if _, err = gitInvocation(ctx, root, 4096, next, nil, "update-index", "--no-split-index"); err != nil {
		return observation, err
	}
	if err := applyIndexImages(ctx, root, proposal.Snapshot.Files, next); err != nil {
		return observation, err
	}
	updated, err := readIndex(next)
	if err != nil {
		return observation, err
	}
	if _, err = lock.Write(updated); err != nil {
		return observation, err
	}
	if err = lock.Sync(); err != nil {
		return observation, err
	}
	if err = lock.Close(); err != nil {
		return observation, err
	}
	observation, err = ObserveLanding(ctx, proposal, receipt)
	if err != nil || observation.State != "index_repair_available" {
		return observation, errors.New("review: landing state changed during index repair")
	}
	if err = os.Rename(index+".lock", index); err != nil {
		return observation, err
	}
	owned = false
	return ObserveLanding(ctx, proposal, receipt)
}
