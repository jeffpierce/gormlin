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

// Together over MaxSnapshotBytes, every file still shows its diff and lands.
func TestOfferWorktreeOverSnapshotBytes(t *testing.T) {
	f := newWorktreeFixture(t)
	body := strings.Repeat("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde\n", MaxFileBytes/128)
	count := MaxSnapshotBytes/len(body) + 2
	for i := range count {
		f.write(f.worktree.Path, fmt.Sprintf("big-%02d.txt", i), body)
	}
	p := f.offer()
	kept := 0
	for _, file := range p.Snapshot.Files {
		kept += len(file.After.Content)
		if file.Diff.Added != MaxFileBytes/128 {
			t.Errorf("%s: %d lines added", file.Path, file.Diff.Added)
		}
	}
	if len(p.Snapshot.Files) != count || kept > MaxSnapshotBytes {
		t.Fatalf("%d files, %d bytes kept", len(p.Snapshot.Files), kept)
	}
	if _, _, state, cause := f.land(p); state != "landed" {
		t.Fatalf("landing: %s %s", state, cause)
	}
}
