package palace

import "testing"

func TestGraphExpansionWalkReceiptRerankPackHandoff(t *testing.T) {
	seed := walkTestNode("handoff-seed")
	neighbor := walkTestNode("handoff-neighbor")
	edge := ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         seed,
			To:           neighbor,
			RelationType: RelationRelatesTo,
		},
		Class: EdgeClassSemantic,
	}

	walk, err := WalkGraphExpansion(
		[]NodeRef{seed},
		[]ClassedSemanticEdge{edge},
		NewGraphExpansionPolicy(AuthorityIntentCurrent),
		4,
		4,
	)
	if err != nil {
		t.Fatalf("WalkGraphExpansion: %v", err)
	}
	if len(walk.Nodes) != 1 || walk.Nodes[0].Node != neighbor {
		t.Fatalf("walk nodes = %#v, want one reached neighbor", walk.Nodes)
	}

	decision := SoftRelDecision{
		ID:            2,
		RelationType:  RelationRelatesTo,
		RelationClass: SoftRelClassNeutral,
		Outcome:       SoftRelOutcomeAdmitted,
		Rule:          SoftRelRuleDenseFloor,
		Evidence: SoftRelEvidence{
			Sources:        []string{"dense_raw_cosine"},
			DensePresent:   true,
			DenseRawCosine: RelevanceDenseFloor,
		},
	}
	receipt, err := NewGraphPathReceiptFromWalkDecision(walk.Nodes[0], decision)
	if err != nil {
		t.Fatalf("NewGraphPathReceiptFromWalkDecision: %v", err)
	}
	if err := receipt.Validate(); err != nil {
		t.Fatalf("receipt validation: %v", err)
	}

	ranked := XRankRerankExpandedBundle(XRankBundle{
		Seeds: []XRankCandidate{{Ref: seed, QueryScore: 0.9}},
		Expanded: []XRankCandidate{{
			Ref: neighbor, QueryScore: 0.8, Distance: 1,
			Receipts: []GraphPathReceipt{receipt},
		}},
	}, XRankOptions{DistancePenaltyPerHop: 0.1})
	var expanded XRankResult
	for _, result := range ranked {
		if result.Ref == neighbor {
			expanded = result
		}
	}
	if len(expanded.Receipts) != 1 || len(expanded.Receipts[0].Hops) != 1 {
		t.Fatalf("rerank lost path receipt: %+v", expanded)
	}

	packed := PackXRankResults(ranked, map[NodeRef]string{
		seed:     "seed body",
		neighbor: "neighbor body",
	}, 1<<20)
	if !packed.Complete || packed.Truncated || len(packed.Items) != len(ranked) {
		t.Fatalf("packed handoff = %+v, want complete ranked output", packed)
	}
	for _, item := range packed.Items {
		if item.Identity != neighbor.String() {
			continue
		}
		if len(item.Receipts) != 1 || len(item.Receipts[0].Hops) != 1 {
			t.Fatalf("packed item lost complete path receipt: %+v", item)
		}
		item.Receipts[0].Hops[0].Edge.RelationType = "mutated"
		if expanded.Receipts[0].Hops[0].Edge.RelationType == "mutated" {
			t.Fatal("packed receipt aliases rerank output")
		}
		return
	}
	t.Fatalf("packed output omitted expanded identity %q", neighbor.String())
}
