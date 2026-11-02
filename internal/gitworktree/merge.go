package gitworktree

import (
	"context"
	"fmt"
	"log/slog"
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
	_, mergeErr := run(ctx, log, repo, "-c", "user.name=Gormlin", "-c", "user.email=gormlin@localhost", "merge", "--no-ff", "-m", message, branch)
	if mergeErr == nil {
		return run(ctx, log, repo, "rev-parse", "HEAD")
	}
	unmerged, listErr := run(ctx, log, repo, "diff", "--name-only", "--diff-filter=U")
	if listErr == nil && unmerged != "" {
		files := strings.Split(unmerged, "\n")
		if _, abortErr := run(ctx, log, repo, "merge", "--abort"); abortErr != nil {
			return "", fail("merge_abort", "Merge of %s conflicted in %s and could not be aborted: %v", branch, unmerged, abortErr)
		}
		return "", &ConflictError{Branch: branch, Files: files}
	}
	return "", fail("merge_refused", "Merge of %s onto %s was refused with no conflicting files: %v", branch, baseRef, mergeErr)
}
