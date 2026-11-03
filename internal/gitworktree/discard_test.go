package gitworktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workerTree is a worktree made the way the DAG makes one for an attempt, and
// a git runner inside it standing in for the worker.
func workerTree(t *testing.T) (Base, Worktree, func(args ...string) string, func(args ...string) string) {
	t.Helper()
	base, repoGit := testRepo(t)
	wt, err := Create(context.Background(), quietLog(), base, filepath.Join(t.TempDir(), "wt"), "gormlin/run1/alpha-a1")
	if err != nil {
		t.Fatal(err)
	}
	wtGit := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", wt.Path, "-c", "user.name=w", "-c", "user.email=w@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	return base, wt, repoGit, wtGit
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func causeType(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return ""
}

func TestDiscardRefusesBranchWithCommitBeyondBase(t *testing.T) {
	base, wt, repoGit, wtGit := workerTree(t)
	writeFile(t, wt.Path, "a.txt", "alpha\n")
	wtGit("add", "a.txt")
	wtGit("commit", "-q", "-m", "add a.txt")
	tip := wtGit("rev-parse", "HEAD")
	err := Discard(context.Background(), quietLog(), base.Repo, wt.Path, wt.Branch, base.Commit)
	if causeType(err) != "branch_has_work" {
		t.Fatalf("discard of a branch with a commit: %v (type %q), want branch_has_work", err, causeType(err))
	}
	for _, want := range []string{wt.Branch, tip, base.Commit} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %s", err, want)
		}
	}
	if got := repoGit("rev-parse", "refs/heads/"+wt.Branch); got != tip {
		t.Fatalf("branch is at %q after the refused discard, want %s", got, tip)
	}
	if _, statErr := os.Stat(filepath.Join(wt.Path, "a.txt")); statErr != nil {
		t.Fatalf("worktree must stay after the refused discard: %v", statErr)
	}
}

func TestDiscardRefusesUncommittedAndUntrackedChanges(t *testing.T) {
	for _, name := range []string{"f.txt", "untracked.txt"} {
		base, wt, repoGit, _ := workerTree(t)
		writeFile(t, wt.Path, name, "worker\n")
		err := Discard(context.Background(), quietLog(), base.Repo, wt.Path, wt.Branch, base.Commit)
		if causeType(err) != "worktree_has_changes" || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: discard of a dirty worktree: %v, want worktree_has_changes naming it", name, err)
		}
		if repoGit("branch", "--list", wt.Branch) == "" {
			t.Fatalf("%s: branch must stay after the refused discard", name)
		}
		if _, statErr := os.Stat(filepath.Join(wt.Path, name)); statErr != nil {
			t.Fatalf("%s: worktree must stay after the refused discard: %v", name, statErr)
		}
	}
}

func TestDiscardRemovesUntouchedWorktreeAndBranch(t *testing.T) {
	base, wt, repoGit, _ := workerTree(t)
	if err := Discard(context.Background(), quietLog(), base.Repo, wt.Path, wt.Branch, base.Commit); err != nil {
		t.Fatal(err)
	}
	if repoGit("branch", "--list", wt.Branch) != "" {
		t.Fatal("unused branch was not deleted")
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("unused worktree was not removed: %v", err)
	}
}

// Committed and uncommitted work alike differ from base: a committed rename is
// its source and destination, a deletion its path, an untracked file its name.
func TestChangedPathsComparesWithBase(t *testing.T) {
	base, wt, _, wtGit := workerTree(t)
	writeFile(t, wt.Path, "n.txt", "new\n")
	wtGit("add", "n.txt")
	wtGit("commit", "-q", "-m", "add n.txt")
	wtGit("mv", "f.txt", "g.txt")
	wtGit("commit", "-q", "-m", "rename f.txt")
	tip := wtGit("rev-parse", "HEAD")
	if err := os.Remove(filepath.Join(wt.Path, ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, wt.Path, "u.txt", "untracked\n")
	paths, head, err := ChangedPaths(context.Background(), quietLog(), wt.Path, base.Commit)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	if got, want := strings.Join(paths, ","), ".gitattributes,f.txt,g.txt,n.txt,u.txt"; got != want || head != tip {
		t.Fatalf("changed paths %s at %s, want %s at %s", got, head, want, tip)
	}
}
