package gitworktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

func scratchBase(t *testing.T, r *hostgittest.Repo) Base {
	t.Helper()
	base, found, err := Inspect(context.Background(), quietLog(), r.Dir)
	if err != nil || !found {
		t.Fatalf("%v %v", found, err)
	}
	return base
}

// Git LFS set up in the user's own configuration converts files in a worktree
// the host makes; set up only in the repository, the worktree is refused with
// what to do about it.
func TestWorktreeUsesTheUsersGitLFS(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs not installed")
	}
	ctx := context.Background()
	for _, scope := range []string{"--global", "--local"} {
		t.Run(scope, func(t *testing.T) {
			r := hostgittest.New(t)
			for key, value := range map[string]string{"clean": "git-lfs clean -- %f", "smudge": "git-lfs smudge -- %f", "process": "git-lfs filter-process", "required": "true"} {
				r.Git("config", scope, "filter.lfs."+key, value)
			}
			r.Write(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
			r.Write("big.bin", "the real content")
			r.Commit("lfs")
			if pointer := r.Git("show", "HEAD:big.bin"); !strings.Contains(pointer, "git-lfs") {
				t.Fatalf("not an LFS file: %q", pointer)
			}
			path := filepath.Join(filepath.Dir(r.Dir), "wt")
			_, err := Create(ctx, quietLog(), scratchBase(t, r), path, "task")
			if scope == "--local" {
				if err == nil || !strings.Contains(err.Error(), "git lfs install") {
					t.Fatalf("a repository's own filter: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(path, "big.bin")); err != nil || string(data) != "the real content" {
				t.Fatalf("big.bin = %q, %v", data, err)
			}
			if count, err := UncommittedPathCount(ctx, quietLog(), path); err != nil || count != 0 {
				t.Fatalf("%d changed, %v", count, err)
			}
		})
	}
}

// A repository with husky, or any hooks path, lands and makes worktrees; its
// hooks do not run. The new worktree belongs to the repository, by name.
func TestHooksPathRepositoryStillLands(t *testing.T) {
	ctx, log := context.Background(), quietLog()
	r := hostgittest.New(t)
	for _, hook := range []string{"pre-merge-commit", "commit-msg", "post-checkout"} {
		r.Write(".husky/"+hook, "#!/bin/sh\nexit 1\n")
	}
	r.Commit("husky")
	r.Git("config", "core.hooksPath", ".husky")
	base := scratchBase(t, r)
	path := filepath.Join(filepath.Dir(r.Dir), "wt")
	if _, err := Create(ctx, log, base, path, "task"); err != nil {
		t.Fatal(err)
	}
	if owned, reason, err := OwnsLinkedCheckout(ctx, log, base.Repo, path); err != nil || !owned {
		t.Fatalf("the worktree is not the repository's: %q %v", reason, err)
	}
	if err := os.WriteFile(filepath.Join(path, "b.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Git("-C", path, "add", "b.txt")
	r.Git("-C", path, "-c", "core.hooksPath=none", "commit", "-qm", "work")
	if _, err := Merge(ctx, log, base.Repo, base.Ref, "task", "land"); err != nil {
		t.Fatal(err)
	}
	if err := Remove(ctx, log, base.Repo, path); err != nil {
		t.Fatal(err)
	}
}

// Work left uncommitted inside a submodule is still seen, and keeps the checkout.
func TestSubmoduleWorkIsStillSeen(t *testing.T) {
	ctx, log := context.Background(), quietLog()
	r := hostgittest.New(t)
	r.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "./", "sub")
	r.Commit("submodule")
	base := scratchBase(t, r)
	if count, err := UncommittedPathCount(ctx, log, base.Repo); err != nil || count != 0 {
		t.Fatalf("clean: %d %v", count, err)
	}
	r.Write("sub/new.txt", "work\n")
	paths, _, err := ChangedPaths(ctx, log, base.Repo, base.Commit)
	if err != nil || len(paths) != 1 || paths[0] != "sub" {
		t.Fatalf("ChangedPaths: %v %v", paths, err)
	}
	if count, err := UncommittedPathCount(ctx, log, base.Repo); err != nil || count != 1 {
		t.Fatalf("UncommittedPathCount: %d %v", count, err)
	}
}

// A worktree made from a sparse checkout is sparse, as git makes it.
func TestWorktreeOfASparseCheckout(t *testing.T) {
	ctx := context.Background()
	r := hostgittest.New(t)
	r.Write("kept/x", "x")
	r.Write("left/y", "y")
	r.Commit("folders")
	r.Git("sparse-checkout", "set", "kept")
	path := filepath.Join(filepath.Dir(r.Dir), "wt")
	if _, err := Create(ctx, quietLog(), scratchBase(t, r), path, "task"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "left")); !os.IsNotExist(err) {
		t.Fatalf("a folder outside the sparse checkout is there: %v", err)
	}
	if out := r.Git("-C", path, "sparse-checkout", "list"); out != "kept" {
		t.Fatalf("sparse-checkout list: %q", out)
	}
}
