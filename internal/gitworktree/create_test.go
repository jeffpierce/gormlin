package gitworktree

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// testRepo is a throwaway repository in t.TempDir with one commit. Its f.txt
// goes through a required smudge filter of the user's own, so a checkout fails
// exactly when filter.fail.smudge is set to a failing command.
func testRepo(t *testing.T) (Base, func(args ...string) string) {
	t.Helper()
	hostgittest.Isolate(t, t.TempDir())
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("config", "core.hooksPath", filepath.Join(repo, ".git", "test-hooks"))
	git("config", "core.autocrlf", "false")
	git("config", "--global", "filter.fail.clean", "cat")
	git("config", "--global", "filter.fail.smudge", "cat")
	git("config", "--global", "filter.fail.required", "true")
	for name, body := range map[string]string{"f.txt": "x\n", ".gitattributes": "f.txt filter=fail\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "f.txt", ".gitattributes")
	git("commit", "-q", "-m", "base")
	top, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	return Base{Repo: top, Ref: "refs/heads/main", Commit: git("rev-parse", "HEAD")}, git
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func capturedLog() (*slog.Logger, *strings.Builder) {
	b := &strings.Builder{}
	return slog.New(slog.NewTextHandler(b, &slog.HandlerOptions{Level: slog.LevelDebug})), b
}

// A checkout that fails after git created the branch (the 2026-11-03 witness:
// Windows long path) leaves no worktree; the branch this call made, still at
// the base commit, is removed so the attempt name can be used again.
func TestFailedAddRemovesOnlyTheBranchItCreated(t *testing.T) {
	base, git := testRepo(t)
	git("config", "--global", "filter.fail.smudge", "false")
	git("branch", "gormlin/run/other", base.Commit)
	path := filepath.Join(t.TempDir(), "run", "alpha-a1")
	log, logs := capturedLog()
	_, err := Create(context.Background(), log, base, path, "gormlin/run/alpha-a1")
	if err == nil || !strings.Contains(err.Error(), "path length") {
		t.Fatalf("Create error = %v", err)
	}
	if !strings.Contains(logs.String(), "worktree branch removed after failed add") {
		t.Fatalf("no cleanup receipt:\n%s", logs)
	}
	if out := git("branch", "--list", "gormlin/run/*"); out != "gormlin/run/other" {
		t.Fatalf("branches after failed add: %q", out)
	}
	git("config", "--global", "filter.fail.smudge", "cat")
	if _, err = Create(context.Background(), quietLog(), base, path, "gormlin/run/alpha-a1"); err != nil {
		t.Fatalf("re-admission with the same name: %v", err)
	}
}

// A branch that existed before the call is never deleted.
func TestFailedAddLeavesABranchThatAlreadyExisted(t *testing.T) {
	base, git := testRepo(t)
	git("branch", "gormlin/run/alpha-a1", base.Commit)
	log, logs := capturedLog()
	_, err := Create(context.Background(), log, base, filepath.Join(t.TempDir(), "alpha-a1"), "gormlin/run/alpha-a1")
	if err == nil || !strings.Contains(logs.String(), "reason=branch_existed_before_add") {
		t.Fatalf("add over an existing branch: err=%v\n%s", err, logs)
	}
	if out := git("branch", "--list", "gormlin/run/alpha-a1"); out == "" {
		t.Fatal("pre-existing branch was deleted")
	}
}

// A branch that another worktree has checked out is kept.
func TestFailedAddLeavesABranchWithARegisteredWorktree(t *testing.T) {
	base, git := testRepo(t)
	path := filepath.Join(t.TempDir(), "alpha-a1")
	if _, err := Create(context.Background(), quietLog(), base, path, "gormlin/run/alpha-a1"); err != nil {
		t.Fatal(err)
	}
	log, logs := capturedLog()
	cleanupFailedAdd(context.Background(), log, base, path+"-other", "gormlin/run/alpha-a1", false)
	if !strings.Contains(logs.String(), "reason=worktree_registered_for_branch") {
		t.Fatalf("cleanup after a failure with the worktree registered:\n%s", logs)
	}
	if out := git("branch", "--list", "gormlin/run/alpha-a1"); out == "" {
		t.Fatal("branch of a registered worktree was deleted")
	}
}

// An add cut off at a deadline, its own or the caller's, has a registered,
// locked, half-written worktree. All of it goes, and the name can be used again.
func TestAddCutOffAtItsDeadlineLeavesNothing(t *testing.T) {
	for _, whose := range []string{"add", "caller"} {
		t.Run(whose, func(t *testing.T) {
			base, git := testRepo(t)
			// A checkout of the person's whose folder is away (an unplugged drive) stays registered.
			away := filepath.Join(t.TempDir(), "away")
			git("worktree", "add", "-q", "--detach", away)
			if err := os.RemoveAll(away); err != nil {
				t.Fatal(err)
			}
			git("config", "--global", "filter.fail.smudge", "sleep 60")
			ctx := context.Background()
			if whose == "add" {
				addTimeout = 3 * time.Second
				t.Cleanup(func() { addTimeout = AddTimeout })
			} else {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
			}
			path := filepath.Join(t.TempDir(), "run", "alpha-a1")
			log, logs := capturedLog()
			_, err := Create(ctx, log, base, path, "gormlin/run/alpha-a1")
			if err == nil || !strings.Contains(err.Error(), "deadline exceeded") || strings.Contains(err.Error(), "still there") {
				t.Fatalf("Create error = %v\n%s", err, logs)
			}
			if branches, trees := git("branch", "--list", "gormlin/*"), git("worktree", "list", "--porcelain"); branches != "" || strings.Count(trees, "worktree ") != 2 {
				t.Fatalf("left behind: branches %q, worktrees\n%s\n%s", branches, trees, logs)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("the folder is still there: %v", err)
			}
			git("config", "--global", "filter.fail.smudge", "cat")
			if _, err = Create(context.Background(), quietLog(), base, path, "gormlin/run/alpha-a1"); err != nil {
				t.Fatalf("the same name again: %v", err)
			}
		})
	}
}
