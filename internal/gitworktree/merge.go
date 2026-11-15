package gitworktree

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ConflictCode is the typed review outcome for a task branch that does not
// merge cleanly onto the base branch.
const ConflictCode seam.Code = "ERR-REVIEW-CONFLICT"

// ConflictError names the files that conflict. Nothing was merged.
type ConflictError struct {
	Branch string
	Files  []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("%s: branch %s conflicts with the base branch in: %s", ConflictCode, e.Branch, strings.Join(e.Files, ", "))
}

// Merge merges branch into the base branch checked out at repo with a merge
// commit. A conflict is never resolved: the merge is aborted so the checkout
// is exactly as it was, and a ConflictError names the files. The checkout must
// still be on baseRef.
func Merge(ctx context.Context, log *slog.Logger, repo, baseRef, branch, message string) (commit string, err error) {
	current, err := run(ctx, log, repo, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || current != baseRef {
		return "", fail("base_moved", "The base checkout %q is no longer on %s (now %q).", repo, baseRef, current)
	}
	// Refuse existing conflict state before asking Git to merge. Ordinary dirty
	// files remain subject to Git's own merge safeguards.
	unmerged, stateErr := run(ctx, log, repo, "diff", "--name-only", "--diff-filter=U")
	if stateErr != nil {
		return "", fail("merge_state", "Cannot verify base checkout %q before landing: %v", repo, stateErr)
	}
	operation, opErr := run(ctx, log, repo, "rev-parse", "--git-path", "MERGE_HEAD")
	if opErr != nil {
		return "", fail("merge_state", "Cannot verify base checkout %q merge state: %v", repo, opErr)
	}
	if !filepath.IsAbs(operation) {
		operation = filepath.Join(repo, operation)
	}
	if _, statErr := os.Stat(operation); statErr == nil {
		return "", fail("merge_in_progress", "Cannot land %s: base checkout %q already has an unresolved merge. Preserve and resolve that merge first.", branch, repo)
	} else if !os.IsNotExist(statErr) {
		return "", fail("merge_state", "Cannot verify base checkout %q merge state: %v", repo, statErr)
	}
	if unmerged != "" {
		return "", fail("merge_in_progress", "Cannot land %s: base checkout %q has unresolved index paths (%s). Preserve and resolve that operation first.", branch, repo, unmerged)
	}
	target, targetErr := run(ctx, log, repo, "rev-parse", branch+"^{commit}")
	if targetErr != nil {
		return "", fail("merge_target", "Cannot resolve landing target %s: %v", branch, targetErr)
	}
	_, mergeErr := run(ctx, log, repo, "-c", "user.name=Gormlin", "-c", "user.email=gormlin@localhost", "merge", "--no-ff", "-m", message, branch)
	if mergeErr == nil {
		return run(ctx, log, repo, "rev-parse", "HEAD")
	}
	unmerged, listErr := run(ctx, log, repo, "diff", "--name-only", "--diff-filter=U")
	if listErr == nil && unmerged != "" {
		files := strings.Split(unmerged, "\n")
		mergeHead, headErr := run(ctx, log, repo, "rev-parse", "--git-path", "MERGE_HEAD")
		if headErr != nil {
			return "", fail("merge_state", "Merge of %s conflicted in %s; cannot verify whether this invocation owns the merge state: %v", branch, unmerged, headErr)
		}
		if !filepath.IsAbs(mergeHead) {
			mergeHead = filepath.Join(repo, mergeHead)
		}
		contents, statErr := os.ReadFile(mergeHead)
		if statErr != nil {
			return "", fail("merge_state", "Merge of %s conflicted in %s, but no owned MERGE_HEAD exists; preserving checkout state.", branch, unmerged)
		}
		if strings.TrimSpace(string(contents)) != target {
			return "", fail("merge_state", "Merge of %s conflicted in %s, but MERGE_HEAD does not match landing target %s; preserving checkout state.", branch, unmerged, target)
		}
		if _, abortErr := run(ctx, log, repo, "merge", "--abort"); abortErr != nil {
			return "", fail("merge_abort", "Merge of %s conflicted in %s and could not be aborted: %v", branch, unmerged, abortErr)
		}
		return "", &ConflictError{Branch: branch, Files: files}
	}
	return "", fail("merge_refused", "Merge of %s onto %s was refused with no conflicting files: %v", branch, baseRef, mergeErr)
}

// MergeExact merges the immutable approved commit, never the mutable branch
// name. A branch advance after this check cannot expand the approved effect.
func MergeExact(ctx context.Context, log *slog.Logger, repo, baseRef, branch, commit, message string) (string, error) {
	tip, err := BranchTip(ctx, log, repo, branch)
	if err != nil {
		return "", err
	}
	if commit == "" || tip != commit {
		return "", fail("approved_branch_moved", "Task branch %s is at %s, not approved commit %s; no merge attempted.", branch, tip, commit)
	}
	return Merge(ctx, log, repo, baseRef, commit, message)
}
