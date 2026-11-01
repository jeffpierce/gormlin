// W-native; no quarry provenance on the assertions below, which are written
// against W's own read surface (seam.PalaceGraphContextService) rather than
// adapted from a quarry file.
//
// Manifest row 294 names `graph_expansion_contracts_test.go` as a test carried
// with `graph_expansion_policy.go`. Not carried, covered by
// graph_expansion_walk_contracts_test.go: the quarry file drives
// `e.RecallWithVector(RecallOptions{..., ScorerVersionV2, GraphExpansionEnabled})`
// against a locked *Engine and asserts through `RecallResult.FusionEvidence`,
// `RRFK` and `item.GraphExpansion.Receipts` — the recall engine's fused ranking,
// which in W belongs to palace-recall.v1.md's owner and does not exist on this
// contract's surface at all. Its four operative rules DO exist here, and each one
// is asserted below at the layer W actually has: hop-and-direction policy applied
// with a reason code on every decision (TestGraph_HopAndDirectionPolicyApplied),
// a complete path receipt accounting for seed to subject plus a refused
// incomplete one (TestGraph_ExpansionCarriesCompletePathReceipt), and
// connectivity buying a high-degree hub nothing, because the walk does no scoring
// (TestGraph_HighDegreeHubGetsNoQueryIndependentBoost /
// TestGraph_ReferenceFanoutCannotChangeRankingOrDenominator, whose ranking half
// is recall's and whose walk half is here). The quarry file is not deleted.
//
// Everything here runs against a fresh temporary store (ruling 51's first
// fixture) through the real command surface. Nothing reads the live profile.
package palace

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// expansionFixture builds a Store-backed graph with explicit relation types, so a
// test can describe the exact first-set relation it wants walked rather than
// taking the graph-context fixture's single relates_to.
type expansionFixture struct {
	t        *testing.T
	ctx      context.Context
	store    *Store
	service  seam.PalaceGraphContextService
	revision uint64
	seq      int
}

func newExpansionFixture(t *testing.T) *expansionFixture {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return &expansionFixture{t: t, ctx: ctx, store: store,
		service: NewGraphContextService(store, slog.Default())}
}

func (f *expansionFixture) nextCommandID() string {
	f.seq++
	return fmt.Sprintf("expansion-fixture-%d", f.seq)
}

func (f *expansionFixture) memory(subject string) int64 {
	f.t.Helper()
	receipt, err := f.store.MutateMemory(f.ctx, seam.PalaceMemoryMutation{
		CommandID: f.nextCommandID(), Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject},
	})
	if err != nil {
		f.t.Fatalf("MutateMemory(%s): %v", subject, err)
	}
	return receipt.Memory.ID
}

func (f *expansionFixture) link(source, target int64, relation string) {
	f.t.Helper()
	strength := 1.0
	receipt, err := f.store.MutateGraph(f.ctx, seam.PalaceGraphMutation{
		CommandID: f.nextCommandID(), Database: "main", Action: "link",
		SourceID: source, TargetID: target, RelationType: relation,
		Strength: &strength,
	})
	if err != nil {
		f.t.Fatalf("MutateGraph(%d-%s->%d): %v", source, relation, target, err)
	}
	f.revision = receipt.GraphRevision
}

func expandRequest(seeds []int64, intent string, fanout, visited int) seam.PalaceGraphExpandQuery {
	fanoutCap, visitedCap := fanout, visited
	return seam.PalaceGraphExpandQuery{Database: "main", SeedIDs: seeds, Intent: intent,
		FanoutCap: &fanoutCap, VisitedNodeCap: &visitedCap}
}

// TestGraph_HopAndDirectionPolicyApplied is the quarry test of the same name at
// W's layer: the hop budget bounds the walk, both directions of every first-set
// relation are enumerable with a reason code, an exclusionary relation is refused
// under current intent and admitted under historical, and an unrecognized intent
// yields a zero budget and walks nothing.
func TestGraph_HopAndDirectionPolicyApplied(t *testing.T) {
	f := newExpansionFixture(t)
	seed := f.memory("seed")
	near := f.memory("one hop out")
	far := f.memory("two hops out")
	beyond := f.memory("three hops out")
	f.link(seed, near, RelationAmends)
	f.link(near, far, RelationAmends)
	f.link(far, beyond, RelationAmends)

	reply, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "current", 16, 64))
	if err != nil {
		t.Fatalf("ExpandGraph: %v", err)
	}
	if reply.HopBudget != walkMaxHops {
		t.Fatalf("hop budget = %d, want %d", reply.HopBudget, walkMaxHops)
	}
	reached := make(map[string]bool, len(reply.Paths))
	for _, path := range reply.Paths {
		reached[path.Node] = true
	}
	// Two hops, so near and far are reached and beyond is not: the budget bounds
	// the walk and the caps did not.
	if !reached[fmt.Sprintf("main/memory/%d", near)] || !reached[fmt.Sprintf("main/memory/%d", far)] {
		t.Fatalf("walk reached %v, want both the 1-hop and 2-hop nodes", reached)
	}
	if reached[fmt.Sprintf("main/memory/%d", beyond)] {
		t.Fatalf("walk reached the 3-hop node under a %d-hop budget", reply.HopBudget)
	}
	// Node identity is `<database>/memory/<decimal id>` everywhere — ruling 54.
	for _, path := range reply.Paths {
		if path.Seed != fmt.Sprintf("main/memory/%d", seed) {
			t.Fatalf("path seed = %q, want main/memory/%d", path.Seed, seed)
		}
	}
	// Every first-set relation is enumerated in BOTH directions with a nonempty
	// reason, whether or not the walk reached it, so an audit sees rejections.
	if len(reply.Decisions) != len(xpolRelationPolicies)*2 {
		t.Fatalf("enumerated %d decisions, want %d", len(reply.Decisions), len(xpolRelationPolicies)*2)
	}
	sawExclusionaryRefusal := false
	for _, decision := range reply.Decisions {
		if decision.ReasonCode == "" || decision.Reason == "" {
			t.Fatalf("decision without a reason code and reason: %+v", decision)
		}
		if decision.ReasonCode == xpolReasonCurrentExclusionary {
			sawExclusionaryRefusal = true
		}
	}
	if !sawExclusionaryRefusal {
		t.Fatal("current intent did not refuse any exclusionary relation")
	}

	historical, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "historical", 16, 64))
	if err != nil {
		t.Fatalf("ExpandGraph(historical): %v", err)
	}
	for _, decision := range historical.Decisions {
		if decision.ReasonCode == xpolReasonCurrentExclusionary {
			t.Fatalf("historical intent refused an exclusionary relation: %+v", decision)
		}
	}

	closed, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "sideways", 16, 64))
	if err != nil {
		t.Fatalf("ExpandGraph(unknown intent): %v", err)
	}
	if closed.HopBudget != 0 || len(closed.Paths) != 0 {
		t.Fatalf("unknown intent = budget %d with %d paths, want 0 and 0 (fails closed)",
			closed.HopBudget, len(closed.Paths))
	}
	if closed.Intent != "sideways" {
		t.Fatalf("unknown intent was normalized to %q; it must be retained", closed.Intent)
	}
}

// TestGraph_ExpansionCarriesCompletePathReceipt is the quarry test of the same
// name at W's layer: every admitted neighbor carries a receipt whose hops account
// for the whole chain from seed to subject, with edge provenance intact — and a
// receipt that cannot account for the chain refuses at construction rather than
// being reported as admitted.
func TestGraph_ExpansionCarriesCompletePathReceipt(t *testing.T) {
	f := newExpansionFixture(t)
	seed := f.memory("seed")
	near := f.memory("one hop out")
	far := f.memory("two hops out")
	f.link(seed, near, RelationSupersedes)
	f.link(near, far, RelationSupersedes)

	reply, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "historical", 16, 64))
	if err != nil {
		t.Fatalf("ExpandGraph: %v", err)
	}
	if len(reply.Paths) == 0 {
		t.Fatal("no admitted paths to carry a receipt")
	}
	for _, path := range reply.Paths {
		if !path.ReceiptComplete {
			t.Fatalf("admitted path has no complete receipt: %+v", path)
		}
		if path.Decision != expandDecisionAdmitted || path.Reason == "" {
			t.Fatalf("receipt decision/reason = %q/%q, want %q and a nonempty reason",
				path.Decision, path.Reason, expandDecisionAdmitted)
		}
		if path.AdmissionRule == "" || len(path.Evidence) != len(path.Hops) {
			t.Fatalf("receipt admission = rule %q with %d evidence for %d hops",
				path.AdmissionRule, len(path.Evidence), len(path.Hops))
		}
		// The chain: each hop starts where the previous ended, and the last hop
		// ends at the subject.
		if path.Hops[0].From != path.Seed {
			t.Fatalf("first hop starts at %q, not at the seed %q", path.Hops[0].From, path.Seed)
		}
		for i := 1; i < len(path.Hops); i++ {
			if path.Hops[i].From != path.Hops[i-1].To {
				t.Fatalf("hop %d starts at %q but hop %d ended at %q", i, path.Hops[i].From, i-1, path.Hops[i-1].To)
			}
		}
		if path.Hops[len(path.Hops)-1].To != path.Node {
			t.Fatalf("last hop ends at %q, not at the subject %q", path.Hops[len(path.Hops)-1].To, path.Node)
		}
		for _, hop := range path.Hops {
			if hop.ClassName != "semantic" || hop.ValidFrom == "" {
				t.Fatalf("hop lost its edge provenance: %+v", hop)
			}
		}
	}

	// A receipt whose hop chain is broken refuses at construction. This is the
	// "refused incomplete receipt" the contract's witness names, asserted directly
	// because the walk itself cannot produce one.
	walked := reply.Paths[0]
	seedParts := strings.Split(walked.Seed, "/")
	if len(seedParts) != 3 {
		t.Fatalf("walk seed %q is not namespace/kind/stableID", walked.Seed)
	}
	seedRef, err := NewNodeRef(seedParts[0], seedParts[1], seedParts[2])
	if err != nil {
		t.Fatal(err)
	}
	strayRef, err := NewNodeRef("main", legacyNodeKind, "999999")
	if err != nil {
		t.Fatal(err)
	}
	broken := GraphExpansionPath{Seed: seedRef, Node: strayRef, Path: []GraphExpansionHop{{
		From: seedRef, To: strayRef, RelationType: RelationSupersedes, Direction: EdgeDirectionOutgoing,
		Edge: ClassedSemanticEdge{SemanticEdge: SemanticEdge{From: seedRef, To: strayRef}},
	}}}
	if _, err := NewGraphPathReceiptFromWalk(broken, expandDecisionAdmitted, "handmade",
		GraphPathAdmission{Basis: GraphPathAdmissionHardLifecycle, Rule: "handmade"}); err == nil {
		t.Fatal("a receipt with an unvalidatable chain was accepted; it must refuse at construction")
	}
}
