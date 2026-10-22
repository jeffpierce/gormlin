package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func ObserveRevert(ctx context.Context, original Proposal, receipt RevertReceipt) (seam.ReviewRecovery, error) {
	out := seam.ReviewRecovery{State: "unresolved", Commit: receipt.Commit}
	if err := receipt.Snapshot.Verify(); err != nil {
		return out, err
	}
	root := receipt.Snapshot.Repository
	if _, err := repositoryRoot(ctx, root); err != nil {
		return out, err
	}
	ref, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || ref != receipt.Ref {
		out.Reason = "The checked-out branch differs from the retained revert target."
		return out, nil
	}
	head, err := gitText(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return out, err
	}
	out.ObservedHead = head
	if head == receipt.Snapshot.BaseCommit {
		if err := checkInverseCurrent(ctx, receipt.Snapshot); err != nil {
			out.Reason = err.Error()
			return out, nil
		}
		out.State, out.Reason = "not_applied", "The inverse commit is not current; all retained revert preimages match. A new explicit revert can be offered."
		return out, nil
	}
	out, err = ObserveLanding(ctx, inverseProposal(original, receipt), receipt.LandingReceipt)
	if err != nil || (out.State != "landed" && out.State != "index_repair_available") {
		return out, err
	}
	needsWork := false
	for _, file := range receipt.Snapshot.Files {
		image, err := workingImage(root, file.Path)
		if err != nil {
			return out, err
		}
		if workingMatches(image, file.After, receipt.Snapshot.Semantics) {
			continue
		}
		if !workingMatches(image, file.Before, receipt.Snapshot.Semantics) {
			out.State, out.Reason = "unresolved", "A selected working file has a newer edit: "+file.Path
			return out, nil
		}
		needsWork = true
	}
	if needsWork || out.State == "index_repair_available" {
		out.State, out.Reason = "revert_repair_available", "The exact inverse commit is current. Remaining selected index/files match retained preimages and can be synchronized; unrelated edits will be preserved."
	} else {
		out.State, out.Reason = "reverted", "The inverse commit, selected index entries, and selected working files match the retained inverse."
	}
	return out, nil
}

func workingMatches(actual, expected FileImage, config FileSemantics) bool {
	if actual.Exists != expected.Exists || actual.SHA256 != expected.SHA256 {
		return false
	}
	if !actual.Exists || actual.Mode == expected.Mode {
		return true
	}
	regular := actual.Mode == "100644" || actual.Mode == "100755"
	return regular && ((!config.FileMode && (expected.Mode == "100644" || expected.Mode == "100755")) || (!config.Symlinks && expected.Mode == "120000"))
}

// FinishRevert never creates another commit. It only completes the exact
// retained inverse already at HEAD, checking each file again before replacing
// it. The index lock excludes cooperating Git writers, not external editors.
func FinishRevert(ctx context.Context, original Proposal, receipt RevertReceipt) (seam.ReviewRecovery, error) {
	observation, err := ObserveRevert(ctx, original, receipt)
	if err != nil || observation.State == "reverted" {
		return observation, err
	}
	if observation.State != "revert_repair_available" {
		return observation, errors.New("review: retained revert repair no longer applies")
	}
	if _, err := RepairLandingIndex(ctx, inverseProposal(original, receipt), receipt.LandingReceipt); err != nil {
		return observation, err
	}
	root := receipt.Snapshot.Repository
	index, err := gitText(ctx, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return observation, err
	}
	lock, err := os.OpenFile(index+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return observation, err
	}
	defer func() { _ = lock.Close(); _ = os.Remove(index + ".lock") }()
	observation, err = ObserveRevert(ctx, original, receipt)
	if err != nil || (observation.State != "revert_repair_available" && observation.State != "reverted") {
		return observation, errors.New("review: revert state changed before file synchronization")
	}
	for _, file := range receipt.Snapshot.Files {
		if err := ctx.Err(); err != nil {
			return observation, err
		}
		ref, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
		if err != nil || ref != receipt.Ref {
			return observation, errors.New("review: revert branch changed during synchronization")
		}
		head, err := gitText(ctx, root, "rev-parse", "HEAD")
		if err != nil || head != receipt.Commit {
			return observation, errors.New("review: revert HEAD changed during synchronization")
		}
		if err := replaceRevertedFile(root, file, receipt.Snapshot.Semantics); err != nil {
			return observation, err
		}
	}
	return ObserveRevert(ctx, original, receipt)
}

func replaceRevertedFile(root string, file FileChange, config FileSemantics) error {
	if _, err := literalPath(root, file.Path); err != nil {
		return err
	}
	current, err := workingImage(root, file.Path)
	if err != nil {
		return err
	}
	if workingMatches(current, file.After, config) {
		return nil
	}
	if !workingMatches(current, file.Before, config) {
		return fmt.Errorf("review: selected file changed before inverse write: %s", file.Path)
	}
	target := filepath.Join(root, filepath.FromSlash(file.Path))
	if !file.After.Exists {
		return os.Remove(target)
	}
	if digest(file.After.Content) != file.After.SHA256 {
		return errors.New("review: inverse content digest mismatch")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".gormlin-revert-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if file.After.Mode == "120000" && config.Symlinks {
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := os.Remove(name); err != nil {
			return err
		}
		if err := os.Symlink(string(file.After.Content), name); err != nil {
			return err
		}
	} else {
		_, writeErr := tmp.Write(file.After.Content)
		if writeErr == nil {
			writeErr = tmp.Sync()
		}
		if closeErr := tmp.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			return writeErr
		}
		mode := os.FileMode(0644)
		if file.After.Mode == "100755" {
			mode = 0755
		}
		if err := os.Chmod(name, mode); err != nil {
			return err
		}
	}
	current, err = workingImage(root, file.Path)
	if err != nil {
		return err
	}
	if !workingMatches(current, file.Before, config) {
		return fmt.Errorf("review: file changed while preparing inverse: %s", file.Path)
	}
	return os.Rename(name, target)
}
