package runartifacts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRemovedCheckoutReadsCommittedContentFromAttemptBranch(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "--quiet", "-b", "main")
	gitRun(t, repo, "config", "user.name", "Fixture")
	gitRun(t, repo, "config", "user.email", "fixture@example.invalid")
	gitRun(t, repo, "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("branch bytes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", "--", "file.txt")
	gitRun(t, repo, "commit", "--quiet", "-m", "base")
	gitRun(t, repo, "checkout", "--quiet", "-b", "gormlin/run/task-a1")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("attempt bytes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "commit", "--quiet", "-am", "attempt")
	commit := gitRun(t, repo, "rev-parse", "HEAD")
	missing := filepath.Join(t.TempDir(), "removed-checkout")
	item := pathIdentity{repository: missing, path: "file.txt", branchRepo: repo, branch: "gormlin/run/task-a1"}
	observation := observeBranchPath(context.Background(), item)
	if !observation.Known || !observation.Exists || observation.BranchCommit != commit || observation.Digest != digest([]byte("attempt bytes\n")) {
		t.Fatalf("branch observation=%+v", observation)
	}
	key := canonicalLocationID(missing, "workspace", "file.txt") + "\x00file.txt"
	group, _, gotCommit, _ := proposalFileState(context.Background(), nil, "proposal", "proposed", missing, canonicalLocationID(missing, "workspace", "file.txt"), "snapshot", "review", "file.txt", true, map[string]pathObservation{key: observation}, &catalogSnapshot{})
	if group != seam.RunArtifactCommitted || gotCommit != commit {
		t.Fatalf("artifact group=%q commit=%q", group, gotCommit)
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
