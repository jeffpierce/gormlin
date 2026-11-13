package palace

// graph_context_order_test.go — Gormlin-native; nothing ported. The earlier implementation had
// no equivalent test because it had no ordering rule here: it rendered
// its node map in Go map order. This file is the targeted regression support for
// the ordering rule (2026-09-22), which makes the stage itself render in
// ascending memory id, and it asserts the stage's own published order
// (GraphContext.NodeOrder) rather than the wire's independent re-sort, so a
// regression inside the stage cannot hide behind graph_context_wire.go's
// belt-and-braces sort.
//
// Named split from graph_context_test.go, which is at its 300-line bound; it
// reuses that file's Store-backed graphContextFixture unchanged.

import (
	"context"
	"testing"
)

// TestBuildGraphContext_NodeOrderIsAscendingInsideTheStage is the ordering
// observation. The fixture links its seed to five neighbours in DESCENDING id
// order, so insertion order, BFS discovery order and ascending id order are three
// different orders and only one of them can be the one the stage publishes.
func TestBuildGraphContext_NodeOrderIsAscendingInsideTheStage(t *testing.T) {
	ctx := context.Background()
	fixture := newGraphContextFixture(t)

	seed := fixture.memory("seed")
	neighbours := []int64{
		fixture.memory("neighbour-a"),
		fixture.memory("neighbour-b"),
		fixture.memory("neighbour-c"),
		fixture.memory("neighbour-d"),
		fixture.memory("neighbour-e"),
	}
	// Link highest id first: the edge slices the walk reads are in descending
	// target order, so an unordered render pass would publish that order.
	for i := len(neighbours) - 1; i >= 0; i-- {
		fixture.link(seed, neighbours[i])
	}

	view := fixture.view()
	defer view.Release()

	built, err := BuildGraphContext(ctx, view, []int64{seed}, 1, "summary")
	if err != nil {
		t.Fatalf("BuildGraphContext: %v", err)
	}

	want := append([]int64{seed}, neighbours...)
	if len(built.NodeOrder) != len(want) {
		t.Fatalf("NodeOrder = %v, want the %d rendered nodes", built.NodeOrder, len(want))
	}
	for i := range want {
		if built.NodeOrder[i] != want[i] {
			t.Fatalf("NodeOrder = %v, want ascending %v", built.NodeOrder, want)
		}
	}

	// The published order must describe the map it was rendered from: exactly
	// the keys of Nodes, no id the render pass skipped and none it never reached.
	if len(built.NodeOrder) != len(built.Nodes) {
		t.Fatalf("NodeOrder holds %d ids for %d rendered nodes", len(built.NodeOrder), len(built.Nodes))
	}
	for _, id := range built.NodeOrder {
		if _, rendered := built.Nodes[id]; !rendered {
			t.Fatalf("NodeOrder names memory %d, which was not rendered into Nodes", id)
		}
	}

	// Determinism over one Generation: the same View must produce the same order.
	// A map-order render passes this only by luck, and not repeatably.
	for attempt := 0; attempt < 8; attempt++ {
		again, err := BuildGraphContext(ctx, view, []int64{seed}, 1, "summary")
		if err != nil {
			t.Fatalf("BuildGraphContext (repeat %d): %v", attempt, err)
		}
		for i := range want {
			if again.NodeOrder[i] != want[i] {
				t.Fatalf("repeat %d NodeOrder = %v, want ascending %v", attempt, again.NodeOrder, want)
			}
		}
	}
}

// TestBuildGraphContext_NodeOrderCoversFullModeToo pins that the ordering is the
// render pass's, not one mode's: full mode takes the other branch of the same
// loop (raw subject rather than the bounded summary) and must publish the same
// ascending order.
func TestBuildGraphContext_NodeOrderCoversFullModeToo(t *testing.T) {
	ctx := context.Background()
	fixture := newGraphContextFixture(t)

	seed := fixture.memory("full-seed")
	high := fixture.memory("full-high")
	low := fixture.memory("full-low")
	fixture.link(seed, high)
	fixture.link(low, seed) // reached through the in-edge pass, discovered last

	view := fixture.view()
	defer view.Release()

	built, err := BuildGraphContext(ctx, view, []int64{seed}, 1, "full")
	if err != nil {
		t.Fatalf("BuildGraphContext: %v", err)
	}
	want := []int64{seed, high, low}
	if len(built.NodeOrder) != len(want) {
		t.Fatalf("full-mode NodeOrder = %v, want %v", built.NodeOrder, want)
	}
	for i := range want {
		if built.NodeOrder[i] != want[i] {
			t.Fatalf("full-mode NodeOrder = %v, want ascending %v", built.NodeOrder, want)
		}
	}
}
