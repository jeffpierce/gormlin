// ported from the earlier implementation
// ported 2026-09-21
// seam adaptation: the earlier test built fixtures directly against a locked
// *Engine (NewNamed, e.Set, e.Link) and called e.BuildGraphContext. This
// port builds fixtures through the real Store command surface — Open,
// MutateMemory, MutateGraph — the seam's fresh-temporary-store fixture
// — then AcquireView and calls the free-function
// BuildGraphContext(ctx, view, ...).
// divergences: the walk selects one whole level at a time in ascending memory
// ID and expands every admitted node at an expandable depth, so the two
// depth-2 cases below count every node the cap cut; their numbers are
// derived for that walk. The depth-1 case is unchanged.
package palace

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// graphContextFixture is a small Store-backed builder so each test can
// describe its graph as parent/child pairs without repeating the
// MutateMemory/MutateGraph ceremony. It is local to this file only.
type graphContextFixture struct {
	t        *testing.T
	ctx      context.Context
	store    *Store
	revision uint64
	seq      int
}

func newGraphContextFixture(t *testing.T) *graphContextFixture {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	closeOnCleanup(t, store)
	return &graphContextFixture{t: t, ctx: ctx, store: store}
}

func (f *graphContextFixture) nextCommandID() string {
	f.seq++
	return fmt.Sprintf("graph-context-fixture-%d", f.seq)
}

func (f *graphContextFixture) memory(subject string) int64 {
	f.t.Helper()
	receipt, err := f.store.MutateMemory(f.ctx, seam.PalaceMemoryMutation{
		CommandID: f.nextCommandID(),
		Database:  "main",
		Action:    "save",
		Memory:    seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject},
	})
	if err != nil {
		f.t.Fatalf("MutateMemory(%s): %v", subject, err)
	}
	return receipt.Memory.ID
}

func (f *graphContextFixture) link(source, target int64) {
	f.t.Helper()
	strength := 1.0
	receipt, err := f.store.MutateGraph(f.ctx, seam.PalaceGraphMutation{
		CommandID:    f.nextCommandID(),
		Database:     "main",
		Action:       "link",
		SourceID:     source,
		TargetID:     target,
		RelationType: RelationRelatesTo,
		Strength:     &strength,
	})
	if err != nil {
		f.t.Fatalf("MutateGraph(%d->%d): %v", source, target, err)
	}
	f.revision = receipt.GraphRevision
}

func (f *graphContextFixture) view() View {
	f.t.Helper()
	view, err := f.store.AcquireView(f.ctx, "main")
	if err != nil {
		f.t.Fatalf("AcquireView: %v", err)
	}
	return view
}

// TestBuildGraphContext_OmittedNodesCountsCapDrops is task #40 Part B's
// regression test, ported. ctx.OmittedNodes used to be structurally
// unreachable: the BFS gates every addition to `visited` on
// `len(visited) < cap` (see graph_context.go), so `visited` can never exceed
// cap, and the render loop's `nodeCount >= cap` guard — which looks at a map
// that can never be over-cap — therefore never fires. This test builds a hub
// with more direct neighbours than maxGraphNodes(30) allows through a single
// seed's budget, and asserts the counter comes back nonzero.
func TestBuildGraphContext_OmittedNodesCountsCapDrops(t *testing.T) {
	f := newGraphContextFixture(t)

	hubID := f.memory("hub")

	const numChildren = 40 // > maxGraphNodes(30), so some children must be dropped
	for i := 0; i < numChildren; i++ {
		childID := f.memory("child")
		f.link(hubID, childID)
	}

	view := f.view()
	defer view.Release()
	gctx, err := BuildGraphContext(context.Background(), view, []int64{hubID}, 1, "summary")
	if err != nil {
		t.Fatalf("BuildGraphContext: %v", err)
	}
	if gctx == nil {
		t.Fatal("expected non-nil GraphContext")
	}

	// cap = maxGraphNodes + len(seedIDs) = 30 + 1 = 31: the hub plus 30 of
	// its 40 children fit in the budget, so exactly 10 children must be
	// reported as omitted.
	const wantOmitted = numChildren - maxGraphNodes
	if gctx.OmittedNodes != wantOmitted {
		t.Errorf("OmittedNodes = %d, want %d (numChildren=%d, maxGraphNodes=%d)",
			gctx.OmittedNodes, wantOmitted, numChildren, maxGraphNodes)
	}
	if gctx.OmittedNodes <= 0 {
		t.Fatal("OmittedNodes must be > 0 when the BFS cap actually drops nodes — this is the whole point of the regression test")
	}
	if !gctx.Truncated {
		t.Error("Truncated = false despite the cap dropping 10 children, want true")
	}
}

// TestBuildGraphContext_OmittedNodesCountsEveryCutAtDepthTwo pins the exact
// count when the cap cuts only at the last level of a depth-2 walk. This
// shape used to report 4 of the 14 nodes it cut, because a depth-1 node still
// queued when the cap filled was never examined.
//
// Derivation: root has 4 depth-1 children (L1_1..L1_4), each with 10 depth-2
// children of its own, created in that order so the depth-2 memory IDs ascend
// L1_1's ten, then L1_2's, L1_3's and L1_4's. cap = maxGraphNodes(30) + 1
// seed = 31. Level 0 expands root and admits all 4 children (visited=5).
// Level 1 expands all four depth-1 nodes, gathers the 40 depth-2 candidates
// and admits them in ascending memory ID until the cap: 26 fit (all of L1_1's
// and L1_2's, the first 6 of L1_3's), visited=31. The other 14 (L1_3's last 4
// and all 10 of L1_4's) are omitted and counted. Nothing lies beyond depth 2
// and nothing was cut at depth 1, so 14 is the whole truth.
func TestBuildGraphContext_OmittedNodesCountsEveryCutAtDepthTwo(t *testing.T) {
	f := newGraphContextFixture(t)

	rootID := f.memory("root")

	const numL1 = 4
	const childrenPerL1 = 10
	l1IDs := make([]int64, numL1)
	for i := 0; i < numL1; i++ {
		l1ID := f.memory("L1")
		l1IDs[i] = l1ID
		f.link(rootID, l1ID)
	}
	for _, l1ID := range l1IDs {
		for j := 0; j < childrenPerL1; j++ {
			l2ID := f.memory("L2")
			f.link(l1ID, l2ID)
		}
	}

	view := f.view()
	defer view.Release()
	gctx, err := BuildGraphContext(context.Background(), view, []int64{rootID}, 2, "summary")
	if err != nil {
		t.Fatalf("BuildGraphContext: %v", err)
	}
	if gctx == nil {
		t.Fatal("expected non-nil GraphContext")
	}

	// The cap cut 14 real depth-2 nodes and OmittedNodes names all of them.
	const wantOmitted = numL1*childrenPerL1 - (maxGraphNodes - numL1) // 40 - 26
	if gctx.OmittedNodes != wantOmitted {
		t.Errorf("OmittedNodes = %d, want %d (L1_3's last 4 plus L1_4's 10 depth-2 children)",
			gctx.OmittedNodes, wantOmitted)
	}
	if len(gctx.NodeOrder) != maxGraphNodes+1 {
		t.Errorf("rendered %d nodes, want the full cap of %d", len(gctx.NodeOrder), maxGraphNodes+1)
	}
	if !gctx.Truncated {
		t.Error("Truncated = false despite 14 real depth-2 nodes being cut, want true")
	}
}

// TestBuildGraphContext_OmittedNodesCountsCutAfterCapFillsExactly pins the
// case where the cap fills exactly at the end of one level with no overflow
// there. This shape used to report zero omitted nodes while 150 were cut,
// because the walk stopped as soon as the cap filled and never examined the
// depth-1 nodes still queued.
//
// Derivation: root has exactly maxGraphNodes(30) depth-1 children. cap =
// maxGraphNodes(30) + 1 seed = 31, so level 0 admits all 30 (visited goes
// 1 -> 31) and omits nothing. Level 1 still expands every one of those 30
// admitted nodes, because they sit at an expandable depth; their 150 depth-2
// children are candidates, the cap is already full, and all 150 are omitted
// and counted.
func TestBuildGraphContext_OmittedNodesCountsCutAfterCapFillsExactly(t *testing.T) {
	f := newGraphContextFixture(t)
	rootID := f.memory("root")

	const numL1 = maxGraphNodes // exactly fills the cap alongside the seed, zero overflow
	const childrenPerL1 = 5
	l1IDs := make([]int64, numL1)
	for i := 0; i < numL1; i++ {
		l1ID := f.memory("L1")
		l1IDs[i] = l1ID
		f.link(rootID, l1ID)
	}
	for _, l1ID := range l1IDs {
		for j := 0; j < childrenPerL1; j++ {
			l2ID := f.memory("L2")
			f.link(l1ID, l2ID)
		}
	}

	view := f.view()
	defer view.Release()
	gctx, err := BuildGraphContext(context.Background(), view, []int64{rootID}, 2, "summary")
	if err != nil {
		t.Fatalf("BuildGraphContext: %v", err)
	}
	if gctx == nil {
		t.Fatal("expected non-nil GraphContext")
	}

	// Every one of the 150 depth-2 nodes the cap cut is counted.
	const wantOmitted = numL1 * childrenPerL1
	if gctx.OmittedNodes != wantOmitted {
		t.Errorf("OmittedNodes = %d, want %d (every depth-2 child of the 30 admitted depth-1 nodes)", gctx.OmittedNodes, wantOmitted)
	}
	if !gctx.Truncated {
		t.Fatal("Truncated = false despite 150 depth-2 nodes being cut, want true")
	}
}
