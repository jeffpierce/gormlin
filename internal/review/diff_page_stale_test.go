package review

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A later page of a file's diff is read for the snapshot already on screen. If
// the proposal now holds another snapshot, the page is refused typed as stale
// (so the pane offers a reload, not a retry of that offset). A status-only
// revision bump keeps the snapshot, so its pages still read.
func TestRetainedDiffPagePinnedToSnapshotDigest(t *testing.T) {
	rows := make([]seam.ReviewDiffLine, 5)
	for i := range rows {
		rows[i] = seam.ReviewDiffLine{Kind: seam.ReviewLineAdded, Text: "x"}
	}
	snap := Snapshot{Digest: "d1", Repository: "/repo", Files: []FileChange{{Path: "a.txt", After: FileImage{Exists: true, SHA256: "s"},
		Diff: FileDiff{Path: "a.txt", Added: 5, Lines: rows}}}}
	host, endpoint := pagedStore(t, snap)
	ctx := context.Background()
	page := func(digest string) (seam.ReviewReply, error) {
		return host.Query(ctx, endpoint, seam.ReviewQuery{Action: "file", ProposalID: "prop1", Path: "a.txt", Digest: digest, Offset: 2, Limit: 2})
	}
	if reply, err := page("d1"); err != nil || len(reply.Diff.Lines) != 2 || reply.Proposal.Digest != "d1" {
		t.Fatalf("a page for the snapshot on screen: %+v %v", reply.Diff, err)
	}

	// A status-only change: new revision, same snapshot.
	row := host.Store.book.proposals[0]
	row.Proposal.Revision, row.Proposal.State = 2, "approved"
	if reply, err := page("d1"); err != nil || len(reply.Diff.Lines) != 2 || reply.Proposal.Revision != 2 {
		t.Fatalf("a revision bump with the same digest must not invalidate the page: %+v %v", reply.Diff, err)
	}

	// The proposal now holds another snapshot: the old reader's page is stale.
	row.Proposal.Snapshot.Digest = "d2"
	_, err := page("d1")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != "ERR-REVIEW-DIFF-STALE" || typed.UnderlyingCause.Type != "review_diff_stale" ||
		typed.Retryability != seam.RetryAfterUserAction || !strings.Contains(typed.UnderlyingCause.Reason, "expected_digest=d1") ||
		!strings.Contains(typed.UnderlyingCause.Reason, "digest=d2") {
		t.Fatalf("a page for a replaced snapshot must fail typed as stale, naming both digests: %v", err)
	}
	if strings.Contains(typed.Message, "d1") || strings.Contains(typed.Message, "d2") {
		t.Fatalf("the sentence is for the operator; digests stay in the cause: %q", typed.Message)
	}
	// A reader that holds the new snapshot reads on.
	if reply, err := page("d2"); err != nil || len(reply.Diff.Lines) != 2 {
		t.Fatalf("a page for the current snapshot: %+v %v", reply.Diff, err)
	}
}
