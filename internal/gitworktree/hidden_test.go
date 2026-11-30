package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHiddenTrackedPathsNamesAssumeUnchangedAndSkipWorktree(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "--quiet", "-b", "main")
	for _, name := range []string{"plain.txt", "assumed.txt", "skipped.txt"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, repo, "add", "--", name)
	}
	gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "-m", "base")
	got, err := HiddenTrackedPaths(context.Background(), nil, repo)
	if err != nil || len(got) != 0 {
		t.Fatalf("clean checkout: %v err=%v", got, err)
	}
	gitIn(t, repo, "update-index", "--assume-unchanged", "--", "assumed.txt")
	gitIn(t, repo, "update-index", "--skip-worktree", "--", "skipped.txt")
	got, err = HiddenTrackedPaths(context.Background(), nil, repo)
	want := "assume-unchanged: assumed.txt|skip-worktree: skipped.txt"
	if err != nil || strings.Join(got, "|") != want {
		t.Fatalf("got %v err=%v, want %s", got, err, want)
	}
}

func TestNestedRepositoryFindsGitDirectoriesAndFilesBelowARoot(t *testing.T) {
	top := t.TempDir()
	if err := os.MkdirAll(filepath.Join(top, "out", "plain"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := NestedRepository(context.Background(), top, "out/"); err != nil || got != "" {
		t.Fatalf("no repository: %q err=%v", got, err)
	}
	// A repository directory and a linked-checkout style .git file both count.
	for _, dotgit := range []string{"dir", "file"} {
		root := filepath.Join(top, "out", dotgit)
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if dotgit == "dir" {
			err := os.MkdirAll(filepath.Join(root, ".git"), 0o700)
			if err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: elsewhere\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := NestedRepository(context.Background(), top, "out/"+dotgit+"/")
		if err != nil || filepath.Base(got) != ".git" {
			t.Fatalf("%s: found %q err=%v", dotgit, got, err)
		}
	}
	if got, err := NestedRepository(context.Background(), top, "missing/"); err != nil || got != "" {
		t.Fatalf("missing folder: %q err=%v", got, err)
	}
}
