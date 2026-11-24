package gitworktree

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
)

// ResolvedPrefix is an exact local resolution that already covers tips through
// Index. It is needed when folding the tail exposes another conflict.
type ResolvedPrefix struct {
	Index  int    `json:"index"`
	Commit string `json:"commit"`
}

// HeldStart is the saved conflict to reproduce using the full ordered snapshot.
type HeldStart struct {
	Index  int             `json:"index"`
	Into   string          `json:"into_commit"`
	Tip    string          `json:"predecessor_tip"`
	Files  []string        `json:"files"`
	Prefix *ResolvedPrefix `json:"resolved_prefix,omitempty"`
}

// ValidateStartInputs checks the branch names still designate the saved
// commits. A missing branch is allowed only for a recorded empty discard at
// the same commit. The run's base commit is frozen independently of its ref.
func ValidateStartInputs(ctx context.Context, log *slog.Logger, base Base, preds []Predecessor, tips []string) error {
	if len(preds) != len(tips) {
		return fail("start_snapshot_invalid", "The held predecessor and tip counts differ.")
	}
	if err := verifyStartCommit(ctx, log, base.Repo, base.Commit, "run base"); err != nil {
		return err
	}
	for i, p := range preds {
		tip, found, err := branchTip(ctx, log, base.Repo, p.Branch)
		switch {
		case err != nil:
			return fail("start_predecessor_unreadable", "Cannot read held predecessor %s branch %q: %v", p.Task, p.Branch, err)
		case !found && (p.DiscardedTip == "" || p.DiscardedTip != tips[i]):
			return fail("start_predecessor_ref_missing", "Held predecessor %s branch %q at %s is missing without a matching empty discard.", p.Task, p.Branch, tips[i])
		case found && tip != tips[i]:
			return fail("start_predecessor_ref_moved", "Held predecessor %s branch %q moved from %s to %s.", p.Task, p.Branch, tips[i], tip)
		}
		if err := verifyStartCommit(ctx, log, base.Repo, tips[i], "predecessor "+p.Task); err != nil {
			return err
		}
	}
	return nil
}

// IsCommitID checks the spelling of a full Git object ID (SHA-1 or SHA-256).
func IsCommitID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func verifyStartCommit(ctx context.Context, log *slog.Logger, repo, commit, source string) error {
	if !IsCommitID(commit) {
		return fail("start_commit_identity", "The %s must be a full commit ID: %q.", source, commit)
	}
	actual, err := run(ctx, log, repo, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return fail("start_commit_unavailable", "Cannot read the exact %s commit %q: %v", source, commit, err)
	}
	if actual != commit {
		return fail("start_commit_identity", "The %s must be a full commit ID: %q resolved to %s.", source, commit, actual)
	}
	return nil
}

// ReplayHeldStart materializes a possibly pruned synthetic prefix. The caller
// supplies saved tips after ValidateStartInputs. A later hold may start from a
// prior user resolution, which must still be available by its exact ID.
func ReplayHeldStart(ctx context.Context, log *slog.Logger, base Base, preds []Predecessor, tips []string, held HeldStart) ([]PredecessorStart, error) {
	if len(preds) != len(tips) || held.Index < 0 || held.Index >= len(tips) || tips[held.Index] != held.Tip {
		return nil, fail("start_snapshot_invalid", "The held pair does not identify an input in the ordered predecessor snapshot.")
	}
	parents := make([]PredecessorStart, len(preds))
	for i, pred := range preds {
		parents[i] = PredecessorStart{Task: pred.Task, Branch: pred.Branch, Tip: tips[i]}
	}
	current, from := base.Commit, 0
	if p := held.Prefix; p != nil {
		if p.Index < 0 || p.Index >= held.Index {
			return nil, fail("start_snapshot_invalid", "The resolved prefix does not precede the held conflict.")
		}
		if err := verifyStartCommit(ctx, log, base.Repo, p.Commit, "previous resolution"); err != nil {
			return nil, err
		}
		current, from = p.Commit, p.Index+1
		for i := range parents[:from] {
			parents[i].Outcome = "resolved"
		}
	}
	start, _, err := foldStart(ctx, log, base, parents[:held.Index+1], current, from)
	var conflict *StartConflictError
	switch {
	case err == nil:
		return nil, fail("start_conflict_changed", "Held pair %s into %s at index %d did not conflict on replay (start %s).", held.Tip, held.Into, held.Index, start)
	case !errors.As(err, &conflict):
		return nil, err
	case conflict.Index != held.Index || conflict.Into != held.Into || conflict.Tip != held.Tip || !slices.Equal(conflict.Files, held.Files):
		return nil, fail("start_conflict_changed", "Held pair %s into %s at index %d (files %q) replayed as %s into %s at index %d (files %q).",
			held.Tip, held.Into, held.Index, held.Files, conflict.Tip, conflict.Into, conflict.Index, conflict.Files)
	}
	return parents, nil
}

// ContinueHeldStart verifies the submitted resolution covers both members of
// the exact replayed pair, then folds every later tip in its original order.
func ContinueHeldStart(ctx context.Context, log *slog.Logger, base Base, parents []PredecessorStart, held HeldStart, commit string) (string, []PredecessorStart, error) {
	if err := verifyStartCommit(ctx, log, base.Repo, commit, "submitted resolution"); err != nil {
		return "", nil, err
	}
	for _, parent := range []string{held.Into, held.Tip} {
		ok, err := isAncestor(ctx, log, base.Repo, parent, commit)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, fail("start_resolution_ancestry", "Resolution %s does not contain held commit %s.", commit, parent)
		}
	}
	parents[held.Index].Outcome = "resolved"
	return foldStart(ctx, log, base, parents, commit, held.Index+1)
}
