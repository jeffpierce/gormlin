package runartifacts

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run started inside a worker checkout records that checkout as its git base
// (Repo). Once cleanup has removed both the parent checkout and the child's own,
// the child's branch still exists in the repository's common git directory, and
// an observation made through that directory stays Known.
func TestNestedAttemptBranchStaysReadableAfterBothCheckoutsAreRemoved(t *testing.T) {
	main := t.TempDir()
	gitRun(t, main, "init", "--quiet", "-b", "main")
	gitRun(t, main, "config", "user.name", "Fixture")
	gitRun(t, main, "config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(main, "file.txt"), []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "add", "--", "file.txt")
	gitRun(t, main, "commit", "--quiet", "-m", "base")
	root := t.TempDir()
	parent := filepath.Join(root, "parent-run", "task-a1")
	gitRun(t, main, "worktree", "add", "--quiet", "-b", "gormlin/parent-run/task-a1", parent)
	// The nested run's own attempt checkout is made from inside the parent checkout.
	child := filepath.Join(root, "nested-run", "task-a1")
	gitRun(t, parent, "worktree", "add", "--quiet", "-b", "gormlin/nested-run/task-a1", child)
	if err := os.WriteFile(filepath.Join(child, "file.txt"), []byte("nested attempt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, child, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-am", "nested attempt")
	commit := gitRun(t, child, "rev-parse", "HEAD")
	common := filepath.Clean(gitRun(t, parent, "rev-parse", "--path-format=absolute", "--git-common-dir"))

	// Cleanup removes the nested checkout first, then the parent's.
	gitRun(t, main, "worktree", "remove", "--force", child)
	gitRun(t, main, "worktree", "remove", "--force", parent)
	if _, err := os.Stat(parent); err == nil {
		t.Fatal("parent checkout still exists")
	}
	if got := gitRun(t, main, "rev-parse", "--verify", "gormlin/nested-run/task-a1^{commit}"); got != commit {
		t.Fatalf("nested branch tip=%s want %s", got, commit)
	}

	observe := func(origin seam.WorktreeOrigin) pathObservation {
		store := &Store{worktreeAttempts: fixedAttemptWorktree{origin: origin}}
		item := publishedVersion{Version: versionRecord{ID: "version", Intent: "workspace", Repository: child, Path: "file.txt"}, Publication: "publication", Task: "task", Attempt: "attempt"}
		observed := store.observeRunPaths(context.Background(), "nested-run", []publishedVersion{item}, nil, &runReview{}, &catalogSnapshot{}, &catalogTrace{})
		return observed[canonicalLocationID(child, "workspace", "file.txt")+"\x00file.txt"]
	}
	origin := seam.WorktreeOrigin{Repo: parent, Path: child, Branch: "gormlin/nested-run/task-a1", AttemptTerminal: true}
	t.Run("recorded common git directory", func(t *testing.T) {
		withCommon := origin
		withCommon.CommonDir = common
		got := observe(withCommon)
		if !got.Known || !got.Exists || got.BranchCommit != commit || got.Digest != digest([]byte("nested attempt\n")) {
			t.Fatalf("observation after both checkouts were removed=%+v want known at %s", got, commit)
		}
	})
	t.Run("legacy run without it cannot be read once its base checkout is gone", func(t *testing.T) {
		if got := observe(origin); got.Known {
			t.Fatalf("observation through a removed base checkout unexpectedly known: %+v", got)
		}
	})
}
