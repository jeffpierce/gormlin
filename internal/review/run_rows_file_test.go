package review

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func fileRowStore(t *testing.T, proposal Proposal) *Store {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err := jobs.Write(jobfiles.Job{ID: string(proposal.RunID), Kind: "dag", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: proposal})
	return store
}

func fileImage(content string) FileImage {
	return FileImage{Exists: true, Mode: "100644", SHA256: digest([]byte(content)), Content: []byte(content)}
}

func fileChange(path, before, after string) FileChange {
	return FileChange{Path: path, Before: fileImage(before), After: fileImage(after), Index: fileImage(before),
		Diff: FileDiff{Path: path, Added: 1, Removed: 1, Lines: []DiffLine{{Kind: "removed", Text: before}, {Kind: "added", Text: after}}}}
}

// One file's open reads only that file's after bytes and manifest, with the
// stored digest and revision, and the book's proposal is left whole
// (gormlin_bugs:640).
func TestRunProposalFileCarriesOnlyThePathsAfterBytes(t *testing.T) {
	proposal := Proposal{ID: "prop1", RunID: "run1", State: "proposed", Revision: 4,
		Snapshot: Snapshot{Digest: "stored-digest", Repository: "/repo", Files: []FileChange{
			fileChange("a.go", "a before", "a after"), fileChange("b.go", "b before", "b after")}}}
	store := fileRowStore(t, proposal)
	row, err := store.RunProposalFile(context.Background(), "prop1", "p", "run1", "b.go")
	if err != nil {
		t.Fatal(err)
	}
	if row.Revision != 4 || row.ID != "prop1" {
		t.Fatalf("row identity %+v", row)
	}
	var got Proposal
	if err := json.Unmarshal([]byte(row.SnapshotJSON), &got); err != nil {
		t.Fatal(err)
	}
	if got.Snapshot.Digest != "stored-digest" || len(got.Snapshot.Files) != 1 {
		t.Fatalf("projection digest %q files %d", got.Snapshot.Digest, len(got.Snapshot.Files))
	}
	file := got.Snapshot.Files[0]
	if file.Path != "b.go" || string(file.After.Content) != "b after" || file.After.SHA256 != digest([]byte("b after")) {
		t.Fatalf("projected file %+v", file)
	}
	if file.Before.Content != nil || file.Index.Content != nil || file.Diff.Lines != nil {
		t.Fatalf("projection kept before/index bytes or diff lines: %+v", file)
	}
	if file.Before.SHA256 == "" || file.Diff.Added != 1 {
		t.Fatalf("projection lost the manifest: %+v", file)
	}
	kept := store.book.proposals[0].Proposal.Snapshot.Files
	if len(kept) != 2 || kept[1].Diff.Lines == nil || kept[1].Before.Content == nil {
		t.Fatalf("projection changed the book's proposal: %+v", kept)
	}
	if _, err := store.RunProposalFile(context.Background(), "prop1", "p", "other-run", "b.go"); err == nil {
		t.Fatal("a proposal of another run was read")
	}
}

// A run set keeps each repository's files at path, their source digests and
// the set digest; other paths and their sources are left out.
func TestRunProposalFileCutsRunSetToThePath(t *testing.T) {
	source := func(path, digest string) seam.RunReviewFileSource {
		return seam.RunReviewFileSource{Path: path, Sources: []seam.RunReviewSourceReference{{
			RunArtifactSourceRef: seam.RunArtifactSourceRef{SourceID: seam.OpaqueID("src-" + path), SourceKind: "review_proposal"}, Digest: digest}}}
	}
	set := &RunSetSnapshot{Digest: "set-digest",
		Source: seam.RunReviewSetSource{Repositories: []seam.RunReviewRepositorySource{{LocationID: "loc", Repository: "/repo",
			Files: []seam.RunReviewFileSource{source("a.go", "da"), source("b.go", "db")}}}},
		Repositories: []RunRepositorySnapshot{{LocationID: "loc",
			Snapshot: Snapshot{CaptureKind: "run_review_set", Repository: "/repo", Files: []FileChange{fileChange("a.go", "1", "2"), fileChange("b.go", "3", "4")}},
			Files:    []seam.RunReviewFileSource{source("a.go", "da"), source("b.go", "db")}}}}
	store := fileRowStore(t, Proposal{ID: "prop1", RunID: "run1", State: "proposed", Revision: 1, RunSet: set})
	row, err := store.RunProposalFile(context.Background(), "prop1", "p", "run1", "a.go")
	if err != nil {
		t.Fatal(err)
	}
	var got Proposal
	if err := json.Unmarshal([]byte(row.SnapshotJSON), &got); err != nil {
		t.Fatal(err)
	}
	if got.RunSet == nil || got.RunSet.Digest != "set-digest" || len(got.RunSet.Repositories) != 1 {
		t.Fatalf("run set %+v", got.RunSet)
	}
	repo := got.RunSet.Repositories[0]
	if len(repo.Snapshot.Files) != 1 || repo.Snapshot.Files[0].Path != "a.go" || string(repo.Snapshot.Files[0].After.Content) != "2" || repo.Snapshot.Files[0].Diff.Lines != nil {
		t.Fatalf("repository files %+v", repo.Snapshot.Files)
	}
	if len(repo.Files) != 1 || repo.Files[0].Path != "a.go" || repo.Files[0].Sources[0].Digest != "da" {
		t.Fatalf("repository sources %+v", repo.Files)
	}
	if files := got.RunSet.Source.Repositories[0].Files; len(files) != 1 || files[0].Path != "a.go" {
		t.Fatalf("set source files %+v", files)
	}
	if kept := store.book.proposals[0].Proposal.RunSet; len(kept.Repositories[0].Files) != 2 || len(kept.Source.Repositories[0].Files) != 2 || len(kept.Repositories[0].Snapshot.Files) != 2 {
		t.Fatalf("projection changed the book's run set: %+v", kept)
	}
}
