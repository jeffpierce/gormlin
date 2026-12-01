package review

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOfferWorktreeRefusesOversizedChangesetAndKeepsBranch(t *testing.T) {
	f := newWorktreeFixture(t)
	for i := 0; i < MaxFiles+1; i++ {
		f.write(f.worktree.Path, fmt.Sprintf("file-%02d.txt", i), "content")
	}
	_, err := f.store.OfferWorktree(f.ctx, seam.WorktreeOffer{Principal: "p", RunID: "run1", TaskID: "task1", AttemptID: "att1",
		Worktree: seam.WorktreeOrigin{Repo: f.base.Repo, BaseRef: f.base.Ref, BaseCommit: f.base.Commit, Path: f.worktree.Path, Branch: f.worktree.Branch}})
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "changeset_too_large" {
		t.Fatalf("offer error = %T %v, want changeset_too_large", err, err)
	}
	want := fmt.Sprintf("not offered for review: %d files, the limit is %d; the branch is kept", MaxFiles+1, MaxFiles)
	if !strings.Contains(typed.Message, want) || !strings.Contains(typed.UnderlyingCause.Reason, f.base.Commit) {
		t.Fatalf("typed refusal lacks count, limit or base: %+v", typed)
	}
	if _, statErr := os.Stat(f.worktree.Path); statErr != nil {
		t.Fatalf("worktree was removed after refusal: %v", statErr)
	}
	if got := f.git(f.repo, "branch", "--list", f.worktree.Branch); got == "" {
		t.Fatalf("branch %s was removed after refusal", f.worktree.Branch)
	}
}
