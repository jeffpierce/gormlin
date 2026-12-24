package review

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A change of any number of files is offered, read file by file and landed. A
// binary file and one over MaxFileBytes keep their rows and sizes and take
// nothing from the other files' diffs.
func TestOfferWorktreeTakesAnyNumberOfFiles(t *testing.T) {
	f := newWorktreeFixture(t)
	const many = 300
	for i := range many {
		f.write(f.worktree.Path, fmt.Sprintf("file-%03d.txt", i), fmt.Sprintf("content %d\n", i))
	}
	large := strings.Repeat("large line\n", MaxFileBytes/11+1)
	f.write(f.worktree.Path, "large.txt", large)
	f.write(f.worktree.Path, "picture.bin", "a\x00b")
	started := time.Now()
	p := f.offer()
	t.Logf("offered in %s", time.Since(started))
	if len(p.Snapshot.Files) != many+2 {
		t.Fatalf("offered %d files, want %d", len(p.Snapshot.Files), many+2)
	}
	endpoint := seam.SurfaceEndpoint{PrincipalID: "p"}
	read := func(path string) seam.ReviewFileDiff {
		t.Helper()
		reply, err := f.store.Query(f.ctx, endpoint, seam.ReviewQuery{Action: "file", ProposalID: p.ID, Path: path})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return *reply.Diff
	}
	if d := read("file-299.txt"); d.Added != 1 || len(d.Lines) != 2 || d.Lines[1].Text != "content 299" {
		t.Fatalf("last file's diff: %+v", d)
	}
	if d := read("large.txt"); !d.TooLarge || len(d.Lines) != 0 {
		t.Fatalf("large file's diff: %+v", d)
	}
	reply, err := f.store.Query(f.ctx, endpoint, seam.ReviewQuery{Action: "proposal", ProposalID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range reply.Proposal.Files {
		if file.Path == "large.txt" && (!file.TooLarge || file.Size != int64(len(large))) || file.Path == "picture.bin" && (!file.Binary || file.Size != 3) {
			t.Errorf("row %+v", file)
		}
	}
	started = time.Now()
	_, state, proposalState, cause := f.land(p)
	t.Logf("landed in %s", time.Since(started))
	if proposalState != "landed" {
		t.Fatalf("landing: %s %s %s", state, proposalState, cause)
	}
	if got, err := os.ReadFile(filepath.Join(f.repo, "large.txt")); err != nil || string(got) != large {
		t.Fatalf("landed large file: %d bytes, %v", len(got), err)
	}
}

// A build that rewrites a large file between its capture and the moment git
// stores it does not put other bytes behind the captured SHA-256.
func TestLargeFileIsStoredAsCaptured(t *testing.T) {
	f := newWorktreeFixture(t)
	f.write(f.worktree.Path, "large.bin", strings.Repeat("a", MaxFileBytes+1))
	// As every capture does: t.TempDir may be an 8.3 spelling (RUNNER~1).
	root, err := repositoryRoot(f.ctx, f.worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := workingImage(root, "large.bin")
	if err != nil {
		t.Fatal(err)
	}
	f.write(f.worktree.Path, "large.bin", strings.Repeat("b", MaxFileBytes+1))
	files := []FileChange{{Path: "large.bin", After: captured}}
	if err := keepInGit(f.ctx, root, files); err == nil || err.Error() != "review: proposed file changed: large.bin" {
		t.Fatalf("other bytes stored for the captured file: want the changed-file refusal, got %v", err)
	}
}
