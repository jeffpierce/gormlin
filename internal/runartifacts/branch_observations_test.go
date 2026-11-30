package runartifacts

import (
	"context"
	"encoding/json"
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

type fixedAttemptWorktree struct{ origin seam.WorktreeOrigin }

func (r fixedAttemptWorktree) WorktreeOfAttempt(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (*seam.WorktreeOrigin, error) {
	return &r.origin, nil
}

func TestReleasedProposalReadsBranchWhileCheckoutStillExists(t *testing.T) {
	repo, commit := branchWithDirtyCheckout(t)
	origin := seam.WorktreeOrigin{Repo: repo, Path: repo, Branch: "gormlin/run/task-a1"}
	proposal, err := json.Marshal(struct {
		TaskID    seam.OpaqueID `json:"task_id"`
		AttemptID seam.OpaqueID `json:"attempt_id"`
		Snapshot  struct {
			Repository string `json:"repository"`
			Files      []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"snapshot"`
		Worktree seam.WorktreeOrigin `json:"worktree"`
	}{TaskID: "task", AttemptID: "attempt", Snapshot: struct {
		Repository string `json:"repository"`
		Files      []struct {
			Path string `json:"path"`
		} `json:"files"`
	}{Repository: repo, Files: []struct {
		Path string `json:"path"`
	}{{Path: "file.txt"}}}, Worktree: origin})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"landed", "rejected"} {
		t.Run(state, func(t *testing.T) {
			store := &Store{}
			trace := &catalogTrace{}
			key := canonicalLocationID(repo, "workspace", "file.txt") + "\x00file.txt"
			observed := store.observeRunPaths(context.Background(), "run", nil, nil,
				&runReview{proposals: []ProposalRow{{ID: "proposal", SnapshotJSON: string(proposal), State: state}}}, &catalogSnapshot{}, trace)[key]
			if !observed.Known || observed.BranchCommit != commit || observed.Digest != digest([]byte("attempt bytes\n")) {
				t.Fatalf("released proposal observed=%+v commit=%s", observed, commit)
			}
			group, _, gotCommit, _ := proposalFileState(context.Background(), nil, "proposal", state, repo, canonicalLocationID(repo, "workspace", "file.txt"), "snapshot", "review", "file.txt", true,
				map[string]pathObservation{key: observed}, &catalogSnapshot{})
			if group != seam.RunArtifactCommitted || gotCommit != commit {
				t.Fatalf("released proposal state=%s group=%s commit=%s want=%s", state, group, gotCommit, commit)
			}
		})
	}
}

func TestProposallessTerminalPublicationReadsBranchWhileCheckoutExists(t *testing.T) {
	repo, commit := branchWithDirtyCheckout(t)
	store := &Store{worktreeAttempts: fixedAttemptWorktree{origin: seam.WorktreeOrigin{Repo: repo, Path: repo, Branch: "gormlin/run/task-a1", AttemptTerminal: true}}}
	item := publishedVersion{Version: versionRecord{ID: "version", Intent: "workspace", Repository: repo, Path: "file.txt"}, Publication: "publication", Task: "task", Attempt: "attempt"}
	trace := &catalogTrace{}
	observed := store.observeRunPaths(context.Background(), "run", []publishedVersion{item}, nil, &runReview{}, &catalogSnapshot{}, trace)
	out := &catalogSnapshot{}
	if err := store.readPublishedFiles([]publishedVersion{item}, nil, observed, out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 || out.Files[0].Group != seam.RunArtifactCommitted || out.Files[0].ShortCommit != shortCommit(commit) {
		t.Fatalf("proposal-less publication files=%+v want commit %s", out.Files, commit)
	}
}

func branchWithDirtyCheckout(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	gitRun(t, repo, "init", "--quiet", "-b", "main")
	gitRun(t, repo, "config", "user.name", "Fixture")
	gitRun(t, repo, "config", "user.email", "fixture@example.invalid")
	gitRun(t, repo, "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("base bytes\n"), 0600); err != nil {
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
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("uncommitted bytes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return repo, commit
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
