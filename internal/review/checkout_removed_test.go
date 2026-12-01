package review

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// After the worktree sweep removes the checkout of an open changeset, its diff
// still reads from the captured snapshot, and landing or feedback is refused
// in plain words naming the kept branch and its commit.
func TestOpenChangesetWithRemovedCheckoutRefusesByBranchAndCommit(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "shared.txt", "line one\nline two changed\n")
	f.git(f.worktree.Path, "add", "--", "shared.txt")
	f.git(f.worktree.Path, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "change")
	commit := f.git(f.repo, "rev-parse", "refs/heads/"+f.worktree.Branch)
	p := f.offer()
	if err := gitworktree.Remove(f.ctx, nil, f.repo, f.worktree.Path); err != nil {
		t.Fatal(err)
	}
	diff, err := UnifiedDiff(f.ctx, p.Snapshot.Files[0])
	if err != nil || len(diff.Lines) == 0 {
		t.Fatalf("diff from the snapshot after removal: lines=%d err=%v", len(diff.Lines), err)
	}
	_, landErr := LandWithCoAuthors(f.ctx, p, nil, func(LandingReceipt) error { return nil })
	feedbackErr := p.checkWorktreeCurrent(f.ctx) // the check request-changes runs (feedback_worktree.go)
	for name, err := range map[string]error{"landing": landErr, "feedback": feedbackErr} {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != CodeCheckoutRemoved {
			t.Fatalf("%s error = %v, want %s", name, err, CodeCheckoutRemoved)
		}
		if !strings.Contains(typed.Message, f.worktree.Branch) || !strings.Contains(typed.Message, commit) {
			t.Fatalf("%s refusal does not name branch and commit: %q", name, typed.Message)
		}
		t.Logf("%s refusal: %s", name, err)
	}
}
