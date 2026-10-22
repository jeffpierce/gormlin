package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// RevertReceipt retains the inverse preimages before any effect. A restart
// never recaptures different files under an already admitted revert command.
type RevertReceipt struct {
	LandingReceipt
	Snapshot       Snapshot `json:"inverse_snapshot"`
	OriginalCommit string   `json:"original_commit"`
	WorkingApplied bool     `json:"working_applied"`
}

func CaptureInverse(ctx context.Context, original Proposal, landed LandingReceipt) (Snapshot, error) {
	if err := original.Snapshot.Verify(); err != nil {
		return Snapshot{}, err
	}
	if landed.Commit == "" || landed.Ref == "" {
		return Snapshot{}, errors.New("review: exact landed commit/ref is required for revert")
	}
	if err := verifyLandedCommit(ctx, original, landed.Commit); err != nil {
		return Snapshot{}, err
	}
	root, err := repositoryRoot(ctx, original.Snapshot.Repository)
	if err != nil {
		return Snapshot{}, err
	}
	ref, err := gitText(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || ref != landed.Ref {
		return Snapshot{}, errors.New("review: revert requires the original checked-out branch")
	}
	head, err := gitText(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Snapshot{}, err
	}
	if _, err := gitBytes(ctx, root, "merge-base", "--is-ancestor", landed.Commit, head); err != nil {
		return Snapshot{}, errors.New("review: landed commit is not an ancestor of the current branch")
	}
	config, err := semantics(ctx, root)
	if err != nil {
		return Snapshot{}, err
	}
	out := Snapshot{Repository: root, BaseCommit: head, Semantics: config, CaptureKind: original.Snapshot.CaptureKind}
	for _, file := range original.Snapshot.Files {
		current, err := committedImage(ctx, root, head, file.Path)
		if err != nil {
			return Snapshot{}, err
		}
		if !equalImage(current, file.After) {
			return Snapshot{}, fmt.Errorf("review: a later commit changed the selected path: %s", file.Path)
		}
		inverse := FileChange{Path: file.Path, Before: file.After, After: file.Before, Index: file.After}
		inverse.Diff, err = UnifiedDiff(ctx, inverse)
		if err != nil {
			return Snapshot{}, err
		}
		out.Files = append(out.Files, inverse)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return Snapshot{}, err
	}
	out.Digest = digest(raw)
	return out, checkInverseCurrent(ctx, out)
}

func checkInverseCurrent(ctx context.Context, snapshot Snapshot) error {
	if err := snapshot.Verify(); err != nil {
		return err
	}
	head, err := gitText(ctx, snapshot.Repository, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if head != snapshot.BaseCommit {
		return errors.New("review: revert base changed")
	}
	for _, file := range snapshot.Files {
		working, err := readWorkingImage(ctx, snapshot.Repository, file.Path, snapshot.Semantics)
		if err != nil {
			return err
		}
		if !equalImage(working, file.Before) {
			return fmt.Errorf("review: revert would overwrite a working edit: %s", file.Path)
		}
		index, err := stagedImage(ctx, snapshot.Repository, file.Path)
		if err != nil {
			return err
		}
		if !equalImage(index, file.Index) {
			return fmt.Errorf("review: revert would overwrite a staged edit: %s", file.Path)
		}
	}
	return nil
}

func inverseProposal(original Proposal, receipt RevertReceipt) Proposal {
	original.Intent = "Revert: " + original.Intent + "\n\nReverts commit " + receipt.OriginalCommit
	original.Snapshot = receipt.Snapshot
	return original
}
