package review

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Real isolated Git effects exercise the newly shared data boundary. The
// catalog and endpoint ports are fixtures; this is not an operator witness.
func TestWholeRunPartialLandingRetryAndExplicitInversePreserveEachRepository(t *testing.T) {
	ctx := context.Background()
	left, right := newRunSetFixture(t), newRunSetFixture(t)
	for _, f := range []runSetFixture{left, right} {
		f.write("same.txt", "approved combined bytes\n")
		f.write("other.txt", "unrelated staged\n")
		f.git("add", "--", "other.txt")
		f.write("other.txt", "unrelated working\n")
	}
	staged := []string{left.git("diff", "--cached", "--binary"), right.git("diff", "--cached", "--binary")}
	working := []string{left.git("diff", "--binary", "--", "other.txt"), right.git("diff", "--binary", "--", "other.txt")}
	unchanged := runSetFileSource("stable-a")
	unchanged.Path = "stable.txt"
	source := runSetSource(seam.RunReviewRepositorySource{LocationID: "a", Repository: left.root, Files: []seam.RunReviewFileSource{runSetFileSource("a"), unchanged}},
		seam.RunReviewRepositorySource{LocationID: "b", Repository: right.root, Files: []seam.RunReviewFileSource{runSetFileSource("b")}})
	db := runSetLedger(t)
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE dag_tasks(task_id TEXT,run_id TEXT,current_attempt_id TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil, runEndpointFixture{principal: source.PrincipalID}, nil)
	store.SetRunReviewCatalog(&runCatalogFixture{source: source})
	host := &Host{Store: store, ctx: ctx, wake: make(chan struct{}, 1)}
	endpoint := seam.SurfaceEndpoint{PrincipalID: source.PrincipalID}
	capture, err := store.CaptureRunReview(ctx, endpoint, seam.RunReviewCaptureCommand{CommandID: "capture", SourceSet: source.Reference})
	if err != nil {
		t.Fatal(err)
	}
	command := func(id, action string) seam.ReviewActionReceipt {
		t.Helper()
		current, err := store.Read(ctx, endpoint, capture.Proposal.ID)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := host.Command(ctx, endpoint, seam.ReviewCommand{CommandID: seam.OpaqueID(id), ProposalID: current.ID, Revision: current.Revision, Digest: current.reviewDigest(), Action: action})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	execute := func() {
		t.Helper()
		task, action, proposal, found, err := host.claim()
		if err != nil || !found {
			t.Fatalf("claim: %v %v", found, err)
		}
		if action == "revert" {
			host.executeRevert(task, proposal)
		} else {
			host.execute(task, proposal)
		}
	}
	read := func(expected string) Proposal {
		t.Helper()
		proposal, err := store.Read(ctx, endpoint, capture.Proposal.ID)
		if err != nil || proposal.State != expected {
			t.Fatalf("expected %s, got %s: %v", expected, proposal.State, err)
		}
		return proposal
	}
	lock := filepath.Join(right.root, ".git", "index.lock")
	if err := os.WriteFile(lock, []byte("isolated competing writer"), 0600); err != nil {
		t.Fatal(err)
	}
	first := command("approve-whole", "approve")
	if len(first.RepositoryResults) != 2 {
		t.Fatal("whole vector was not durable at admission")
	}
	execute()
	p := read("partially_landed")
	leftCommit := left.git("rev-parse", "HEAD")
	partial, err := host.readRunEffects(ctx, p, "approve")
	if err != nil || partial.Repositories[0].State != "completed" || partial.Repositories[1].State != "failed" || partial.Repositories[1].Landing.Commit != "" {
		t.Fatalf("partial effect lost exact known scope: %+v %v", partial, err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	right.write("same.txt", "new unreviewed bytes\n")
	_, changedErr := host.Command(ctx, endpoint, seam.ReviewCommand{CommandID: "changed-remaining", ProposalID: p.ID, Revision: p.Revision, Digest: p.reviewDigest(), Action: "approve"})
	if changedErr == nil || left.git("rev-parse", "HEAD") != leftCommit {
		t.Fatal("changed remaining capture was silently replaced or successful repository was recommitted")
	}
	right.write("same.txt", "approved combined bytes\n")
	command("retry-remaining", "approve")
	execute()
	p = read("landed")
	if left.git("rev-parse", "HEAD") != leftCommit || right.git("show", "HEAD:same.txt") != "approved combined bytes" {
		t.Fatal("retry duplicated successful commit or lost remaining effect")
	}
	query, err := host.Query(ctx, endpoint, seam.ReviewQuery{Action: "proposal", ProposalID: p.ID})
	if err != nil || len(query.Actions) != 2 || query.Actions[0].Commit != "" || len(query.Actions[0].RepositoryResults) != 2 {
		t.Fatalf("aggregate query invented one commit or lost outcomes: %+v %v", query, err)
	}
	if err := os.WriteFile(lock, []byte("isolated competing inverse writer"), 0600); err != nil {
		t.Fatal(err)
	}
	command("inverse-whole", "revert")
	execute()
	p = read("partially_reverted")
	leftInverse := left.git("rev-parse", "HEAD")
	if leftInverse == leftCommit {
		t.Fatal("explicit inverse did not create actual commit")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	command("retry-inverse-remaining", "revert")
	execute()
	read("reverted")
	if left.git("rev-parse", "HEAD") != leftInverse {
		t.Fatal("explicit inverse retry duplicated a successful inverse")
	}
	for i, f := range []runSetFixture{left, right} {
		if f.git("show", "HEAD:same.txt") != "before" || f.git("diff", "--cached", "--binary") != staged[i] || f.git("diff", "--binary", "--", "other.txt") != working[i] {
			t.Fatal("whole-run effects changed unrelated staged/working bytes or lost inverse")
		}
	}
}
