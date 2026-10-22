package review

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRunSetCapturesAllRepositoriesAndQualifiedEqualPaths(t *testing.T) {
	left, right := newRunSetFixture(t), newRunSetFixture(t)
	left.write("same.txt", "combined current left\n")
	right.write("same.txt", "current right\n")
	left.write("other.txt", "unrelated staged\n")
	left.git("add", "--", "other.txt")
	left.write("other.txt", "unrelated unstaged\n")
	staged, working := left.git("diff", "--cached", "--binary"), left.git("diff", "--binary", "--", "other.txt")
	source := runSetSource(seam.RunReviewRepositorySource{LocationID: "left", Repository: left.root, Files: []seam.RunReviewFileSource{runSetFileSource("left-1"), runSetFileSource("left-2")}},
		seam.RunReviewRepositorySource{LocationID: "right", Repository: right.root, Files: []seam.RunReviewFileSource{runSetFileSource("right-1")}})
	set, err := captureRunSet(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Repositories) != 2 || len(set.Repositories[0].Files) != 1 || len(set.Repositories[0].Files[0].Sources) != 2 {
		t.Fatal("complete multi-repository membership/provenance was not retained")
	}
	p := Proposal{ID: "aggregate", RunID: source.Reference.RunID, CreatedAt: time.Now().UTC(), RunSet: &set}
	p.Origin = &seam.ReviewOrigin{Kind: "run_review_set", RunReviewSet: &seam.RunReviewSetOrigin{Operator: seam.SurfaceEndpoint{PrincipalID: source.PrincipalID}, Parent: source.Parent, SourceSet: source.Reference, CapturedAt: p.CreatedAt}}
	if err := p.verifyOrigin(); err != nil {
		t.Fatal(err)
	}
	l, err := runSetFile(p, "left", "same.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, err := runSetFile(p, "right", "same.txt")
	if err != nil || l.LocationID != "left" || r.LocationID != "right" || l.Lines[2].Text != "combined current left" || r.Lines[2].Text != "current right" {
		t.Fatal("equal relative paths lost their repository identity/current captured bytes")
	}
	if _, err := runSetFile(p, "", "same.txt"); err == nil {
		t.Fatal("ambiguous repository path was guessed")
	}
	if err := p.singleRepository(); err == nil {
		t.Fatal("unresolved multi-repository approval grouping was invented")
	}
	left.write("same.txt", "later edit\n")
	if err := set.Repositories[0].Snapshot.CheckCurrent(context.Background()); err == nil {
		t.Fatal("later selected bytes were not detected")
	}
	if string(set.Repositories[0].Snapshot.Files[0].After.Content) != "combined current left\n" || set.Verify() != nil {
		t.Fatal("immutable capture changed with live files")
	}
	if left.git("diff", "--cached", "--binary") != staged || left.git("diff", "--binary", "--", "other.txt") != working {
		t.Fatal("capture changed unrelated index/worktree bytes")
	}
}

func TestRunCaptureReplayPrecedesMutableCatalogAndFiles(t *testing.T) {
	f := newRunSetFixture(t)
	f.write("same.txt", "current snapshot\n")
	source := runSetSource(seam.RunReviewRepositorySource{LocationID: "repo", Repository: f.root, Files: []seam.RunReviewFileSource{runSetFileSource("file")}})
	catalog := &runCatalogFixture{source: source}
	db := runSetLedger(t)
	store := NewStore(db, nil, runEndpointFixture{principal: source.PrincipalID}, nil)
	store.SetRunReviewCatalog(catalog)
	endpoint := seam.SurfaceEndpoint{PrincipalID: source.PrincipalID}
	command := seam.RunReviewCaptureCommand{CommandID: "capture", SourceSet: source.Reference}
	first, err := store.CaptureRunReview(context.Background(), endpoint, command)
	if err != nil {
		t.Fatal(err)
	}
	if first.Replayed || first.Proposal.Origin == nil || first.Proposal.TaskID != "" || first.Proposal.AttemptID != "" || first.Proposal.StandingAgentID != "" || len(first.Proposal.RepositoryCaptures) != 1 || len(first.Proposal.Files) != 0 {
		t.Fatal("aggregate projection fabricated worker/flat file identities")
	}
	read, err := store.Read(context.Background(), endpoint, first.Proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Snapshot.Files[0].After.SHA256 != first.Proposal.RepositoryCaptures[0].Files[0].AfterSHA256 {
		t.Fatal("single-repo effect adapter substituted capture")
	}
	f.write("same.txt", "later bytes\n")
	store.runCatalog = nil // A committed command must replay without a fresh catalog or file read.
	replay, err := store.CaptureRunReview(context.Background(), endpoint, command)
	if err != nil || !replay.Replayed || replay.Proposal.ID != first.Proposal.ID || replay.Proposal.Digest != first.Proposal.Digest || catalog.resolveCalls != 1 || catalog.validateCalls != 1 {
		t.Fatalf("capture did not replay exact receipt first: %+v %v", replay, err)
	}
	command.SourceSet.CatalogRevision++
	if _, err := store.CaptureRunReview(context.Background(), endpoint, command); err == nil || !strings.Contains(err.Error(), "changed run capture") {
		t.Fatalf("changed command was not refused as replay: %v", err)
	}
	readTx, err := db.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer readTx.Close()
	var absent int
	if err := readTx.QueryRow(context.Background(), `SELECT task_id IS NULL AND attempt_id IS NULL AND operation_id IS NULL AND tool_call_id IS NULL FROM review_proposals WHERE proposal_id=?`, first.Proposal.ID).Scan(&absent); err != nil || absent != 1 {
		t.Fatal("aggregate stored fake worker coordinates")
	}
	resource := FeedbackResource{Command: seam.ReviewCommand{ProposalID: first.Proposal.ID, Revision: 1, Digest: first.Proposal.Digest, Feedback: "Keep this actual feedback"}, RunReviewSet: &RunFeedbackSource{SourceSet: source.Reference, Parent: source.Parent}}
	raw, err := json.Marshal(resource)
	if err != nil || strings.Contains(string(raw), `"identity"`) || strings.Contains(string(raw), `"target"`) {
		t.Fatal("aggregate feedback serialized fake worker identity")
	}
	var input map[string]any
	if json.Unmarshal([]byte(runFeedbackContent(resource).Blocks[0].Text), &input) != nil || input["feedback"] != resource.Command.Feedback || input["source_set"] == nil {
		t.Fatal("feedback lost actual text or exact aggregate reference")
	}
}

func TestRunCaptureVerifiesTrulyEmptyCommitDiffWithoutInventingAPath(t *testing.T) {
	f := newRunSetFixture(t)
	ctx := context.Background()
	snapshot, err := captureManifest(ctx, f.root, []string{"stable.txt"}, "run_review_set")
	if err != nil {
		t.Fatal(err)
	}
	proposal := Proposal{ID: "current-unchanged-capture", Snapshot: snapshot, Intent: "Retain the explicit current capture"}
	if project(proposal).Files[0].Disposition != "unchanged" {
		t.Fatal("unchanged capture was described as a file change")
	}
	landed, err := landWithCheck(ctx, proposal, snapshot.CheckCurrent, func(LandingReceipt) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyLandedCommit(ctx, proposal, landed.Commit); err != nil {
		t.Fatal(err)
	}
	if f.git("diff-tree", "--no-commit-id", "--name-only", "-r", landed.Commit) != "" {
		t.Fatal("unchanged member invented a committed file change")
	}
}
