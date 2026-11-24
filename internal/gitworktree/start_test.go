package gitworktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The 2026-11-16 witness (gormlin_bugs:103): three dependents of one task all
// started at the run base without its commit. A dependent now starts from its
// predecessors' committed code, a fan-in is merged without touching any
// checkout, and a conflict names its files and exact input snapshot. Each new
// worktree also gets the checkout's ignored CLAUDE.md/AGENTS.md (bug 116).
func TestDependentStartsFromPredecessorsCode(t *testing.T) {
	base, git := testRepo(t)
	if err := os.WriteFile(filepath.Join(base.Repo, ".gitignore"), []byte("/CLAUDE.md\n/AGENTS.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".gitignore")
	git("commit", "-q", "-m", "ignore rules")
	base.Commit = git("rev-parse", "HEAD")
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		if err := os.WriteFile(filepath.Join(base.Repo, name), []byte("repo rules\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, log := context.Background(), quietLog()
	branch := func(name, file, body string) Predecessor {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if _, err := Create(ctx, log, base, path, "gormlin/run/"+name); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		in := func(args ...string) string {
			out, err := exec.Command("git", append([]string{"-C", path, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		in("add", file)
		in("commit", "-q", "-m", name)
		if status := in("status", "--porcelain"); status != "" {
			t.Fatalf("worktree %s not clean after copying instructions: %q", name, status)
		}
		return Predecessor{Task: name, Branch: "gormlin/run/" + name, Path: path}
	}
	root := branch("root", "root.txt", "root\n")
	if b, err := os.ReadFile(filepath.Join(root.Path, "CLAUDE.md")); err != nil || string(b) != "repo rules\n" {
		t.Fatalf("CLAUDE.md not copied into the worktree: %q %v", b, err)
	}
	rootTip := git("rev-parse", root.Branch)
	start, parents, err := ResolveStart(ctx, log, base, []Predecessor{root})
	if err != nil || start != rootTip || parents[0].Outcome != "fast_forward" {
		t.Fatalf("single predecessor start = %s %+v %v, want %s", start, parents, err, rootTip)
	}
	other := branch("other", "other.txt", "other\n")
	start, parents, err = ResolveStart(ctx, log, base, []Predecessor{root, other, {Task: "gone", Branch: "gormlin/run/gone", DiscardedTip: base.Commit}})
	if err != nil || parents[1].Outcome != "merged" || parents[2].Outcome != "no_commits" || parents[2].Tip != base.Commit {
		t.Fatalf("fan-in start: %+v %v", parents, err)
	}
	if got, want := git("rev-list", "--parents", "-n", "1", start), start+" "+rootTip+" "+git("rev-parse", other.Branch); got != want {
		t.Fatalf("merge parents = %q, want %q", got, want)
	}
	if files := git("ls-tree", "--name-only", start); !strings.Contains(files, "root.txt") || !strings.Contains(files, "other.txt") {
		t.Fatalf("merged start lacks predecessor files: %q", files)
	}
	clash := branch("clash", "root.txt", "clash\n")
	_, parents, err = ResolveStart(ctx, log, base, []Predecessor{root, other, clash, {Task: "last", Branch: "gormlin/run/last", DiscardedTip: base.Commit}})
	var conflict *StartConflictError
	if !errors.As(err, &conflict) || conflict.Task != "clash" || len(conflict.Files) != 1 || conflict.Files[0] != "root.txt" || conflict.Index != 2 || len(parents) != 4 || conflict.Tip != parents[2].Tip || parents[3].Tip != base.Commit {
		t.Fatalf("conflict = %v, snapshot: %+v", err, parents)
	}
	if got, want := git("rev-list", "--parents", "-n", "1", conflict.Into), conflict.Into+" "+rootTip+" "+parents[1].Tip; got != want {
		t.Fatalf("conflict should retain the exact synthetic prefix: %q, want %q", got, want)
	}
	_, _, err = ResolveStart(ctx, log, base, []Predecessor{root, {Task: "missing", Branch: "gormlin/run/missing"}})
	var refusal seam.TypedError
	if !errors.As(err, &refusal) || refusal.UnderlyingCause.Type != "start_predecessor_ref_missing" {
		t.Fatalf("missing predecessor branch was not refused: %v", err)
	}
}
