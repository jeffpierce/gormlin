// ported from gormlin-app internal/palace/graph_context_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the quarry built fixtures directly against a locked
// *Engine (NewNamed, e.Set, e.Link) and called e.BuildGraphContext. This
// port builds fixtures through the real Store command surface — Open,
// MutateMemory, MutateGraph — the seam's fresh-temporary-store fixture
// (ruling 51) — then AcquireView and calls the free-function
// BuildGraphContext(ctx, view, ...). Edge insertion order is preserved
// exactly (MutateGraph appends to the same OutEdges/InEdges slices the
// quarry's linkLocked did), so the hand-traced BFS derivations in every
// comment below are unchanged and every asserted number is unchanged.
// divergences: none to the three ported assertions; this is the seam's
// mechanical fixture adaptation only.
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
	expected := f.revision
	receipt, err := f.store.MutateGraph(f.ctx, seam.PalaceGraphMutation{
		CommandID:        f.nextCommandID(),
		Database:         "main",
		Action:           "link",
		SourceID:         source,
		TargetID:         target,
		RelationType:     RelationRelatesTo,
		ExpectedRevision: &expected,
		Strength:         &strength,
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

// TestBuildGraphContext_OmittedNodesUndercountsAtDepthTwo documents — it does
// NOT assert correctness of — a known limitation: OmittedNodes is a LOWER
// BOUND, not an exact count, once depth >= 2. See the field doc on
// GraphContext.OmittedNodes (graph_context.go) and the comment above the
// counting loop in BuildGraphContext for the mechanism.
//
// This graph is shaped so the cap fills partway through a THIRD depth-1
// node's own edge walk (leaving some of ITS depth-2 children correctly
// recorded in `dropped`), while a FOURTH depth-1 node is still sitting
// unprocessed in the queue when the outer loop exits — so that fourth
// node's entire set of depth-2 children is never even examined, and
// therefore never reaches `dropped` at all.
//
// The numbers below were derived by hand-tracing the BFS and confirmed by
// the quarry's own run of this test: root has 4 depth-1 children
// (L1_1..L1_4), each with 10 depth-2 children of its own. cap =
// maxGraphNodes(30) + 1 seed = 31. Processing order is root, then L1_1..L1_4
// (FIFO). root -> 4 children costs 4 (visited=5). L1_1's 10 children all fit
// (visited=15). L1_2's 10 children all fit (visited=25). L1_3's children fit
// until the 7th (visited hits 31 after 6), so 4 of L1_3's children land in
// `dropped`. The outer loop then exits (visited==cap) BEFORE L1_4 is ever
// dequeued, so all 10 of L1_4's children are never considered as candidates
// and never appear in `dropped`.
//
// So: reported OmittedNodes == 4 (only L1_3's overflow), while the TRUE
// number of depth-2 nodes that exist but were cut is 14 (L1_3's 4 plus
// L1_4's entirely-unexamined 10). This test pins the REPORTED value at 4 —
// not because 4 is "correct", but so a future traversal-order change does
// not silently move the undercount around unnoticed. The load-bearing
// assertion is OmittedNodes > 0: it still fires at depth 2, it just names
// less than the truth.
func TestBuildGraphContext_OmittedNodesUndercountsAtDepthTwo(t *testing.T) {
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

	// The load-bearing assertion: the cap DID bite at depth 2, and
	// OmittedNodes must still fire (not silently report 0) even though it
	// cannot name every node that was cut.
	if gctx.OmittedNodes <= 0 {
		t.Fatal("OmittedNodes == 0 at depth 2 despite the cap actually cutting nodes — this is a WORSE finding than a mere undercount, it means the field is silent exactly when depth>=2 callers need it most")
	}

	// Pinned to the hand-traced value so a BFS traversal-order change is
	// caught rather than silently shifting the undercount.
	const wantReported = 4
	const trueOmitted = 14 // L1_3's 4 recorded drops + L1_4's 10 unexamined children
	if gctx.OmittedNodes != wantReported {
		t.Errorf("OmittedNodes = %d, want %d (the known-undercounted value; true omitted count is %d) — if this moved, the BFS traversal order changed and the derivation in this test's comment needs re-deriving",
			gctx.OmittedNodes, wantReported, trueOmitted)
	}

	// Truncated is the field that is SUPPOSED to catch what OmittedNodes
	// undercounts here — and it does: the cap really did cut real nodes.
	if !gctx.Truncated {
		t.Error("Truncated = false despite 14 real depth-2 nodes being cut, want true")
	}
}

// TestBuildGraphContext_OmittedNodesIsZeroDespiteRealCutoff is the sharper
// finding behind Truncated's existence: OmittedNodes is not merely a LOWER
// BOUND at depth>=2, it can read EXACTLY ZERO while a real cutoff happened,
// because dropped (in BuildGraphContext) only gains entries when a candidate
// neighbour overflows an ALREADY-DEQUEUED node's edge walk. If the cap
// instead fills EXACTLY at the end of a fully-successful walk — no single
// neighbour overflowed, the running total simply hit the cap on the last one
// that fit — dropped gets nothing from that walk, and every item still
// sitting in the queue (plus its entire subtree) is lost with no trace in
// `dropped` at all.
//
// Derivation: root has exactly maxGraphNodes(30) depth-1 children. cap =
// maxGraphNodes(30) + 1 seed = 31, so root's own edge walk adds all 30
// (visited goes 1 -> 31) with ZERO overflow — nothing lands in `dropped`.
// The outer loop then rechecks `len(visited) < cap`: 31 < 31 is false, so it
// exits immediately, before a SINGLE depth-1 child is ever dequeued. Each of
// those 30 children has 5 depth-2 children of its own (150 total) that are
// therefore never examined as candidates and never touch `dropped` either.
func TestBuildGraphContext_OmittedNodesIsZeroDespiteRealCutoff(t *testing.T) {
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

	// Pinning the known-bad number: if this ever stops being 0, the BFS's
	// traversal order or cap arithmetic changed and this test's derivation
	// needs re-deriving — it is not a "this got fixed" signal on its own.
	if gctx.OmittedNodes != 0 {
		t.Errorf("OmittedNodes = %d, want 0 (this test exists to pin the known-bad exactly-zero case; if it moved, re-derive the comment above)", gctx.OmittedNodes)
	}

	// The load-bearing assertion: Truncated must still say "incomplete" even
	// though OmittedNodes said nothing was cut. This is the whole point —
	// it's what makes Truncated a usable signal where OmittedNodes is not.
	if !gctx.Truncated {
		t.Fatal("Truncated = false despite 150 depth-2 nodes never being examined — Truncated must catch exactly what OmittedNodes misses")
	}
}
