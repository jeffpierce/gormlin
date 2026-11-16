package runartifacts

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// countedReview stands in for the review book's change count: extra moves it,
// and revise makes the first changeset read with a newer revision.
type countedReview struct {
	OwnedRunSources
	extra  uint64
	revise bool
}

func (c *countedReview) ReviewChanges() uint64 { return c.OwnedRunSources.ReviewChanges() + c.extra }

func (c *countedReview) RunReview(ctx context.Context, principal string, run seam.OpaqueID) (RunReviewRows, error) {
	rows, err := c.OwnedRunSources.RunReview(ctx, principal, run)
	rows.Changes += c.extra
	if c.revise && len(rows.Proposals) > 0 {
		rows.Proposals[0].Revision += 10
	}
	return rows, err
}

func diffRevision(reply seam.RunArtifactsReply, path string) int64 {
	for _, file := range reply.Files {
		if file.Path == path && file.Action != nil && file.Action.Kind == "diff" {
			return file.Action.Revision
		}
	}
	return -1
}

// The review is read again only when the book's change count moved, and the
// work part is rebuilt only when what was read differs.
func TestCatalogReviewChangeInvalidatesWorkPart(t *testing.T) {
	f := smallCostFixture(t)
	counted := &countedReview{OwnedRunSources: f.store.sources.(OwnedRunSources)}
	f.store.sources = counted
	first := f.query(t, true)
	base := countsOf(f.store)
	if got := diffRevision(first, "pkg00/file00.go"); got != 1 {
		t.Fatalf("proposed file diff revision = %d, want 1", got)
	}

	counted.extra++
	same := f.query(t, false)
	now := countsOf(f.store)
	if same.SnapshotID != first.SnapshotID || now.review != base.review+1 || now.work != base.work {
		t.Fatalf("count moved, review unchanged: counts %+v -> %+v reused=%v", base, now, same.SnapshotID == first.SnapshotID)
	}
	t.Logf("review count moved, rows unchanged: %s", f.lastRead())

	counted.extra++
	counted.revise = true
	changed := f.query(t, false)
	after := countsOf(f.store)
	if changed.SnapshotID == first.SnapshotID || after.review != now.review+1 || after.work != now.work+1 || diffRevision(changed, "pkg00/file00.go") != 11 {
		t.Fatalf("review changed: counts %+v -> %+v revision=%d", now, after, diffRevision(changed, "pkg00/file00.go"))
	}
	t.Logf("review changed: %s", f.lastRead())
}
