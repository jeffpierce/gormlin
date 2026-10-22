// ported from gormlin-app internal/palace/authority_amendments_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_amendments.go and keeps every assertion. The two
// BundleAmendmentsFromStore tests are not carried: they assert through the quarry
// SemanticEdgeReadStore, which W does not have — see authority_amendments.go's
// header for the value-level tests that cover the same rules.
package palace

import (
	"testing"
	"time"
)

func amendmentTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func amendmentTestEdge(from, to NodeRef, validFrom time.Time, retracted bool) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         from,
			To:           to,
			RelationType: RelationAmends,
			Provenance: Provenance{
				Source:    ProvenanceSourceOperator,
				Actor:     from.StableID,
				CreatedAt: validFrom.Add(time.Minute),
			},
			Confidence: 1,
			Evidence:   []string{"operator receipt"},
			ValidFrom:  validFrom,
			Retracted:  retracted,
		},
		Class: EdgeClassSemantic,
	}
}

func TestBundleAmendmentsKeepsBaseAndOrdersActiveEdges(t *testing.T) {
	base := amendmentTestNode("base")
	older := amendmentTestNode("older")
	newer := amendmentTestNode("newer")
	other := amendmentTestNode("other")
	oldTime := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	newTime := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)

	results := []NodeRef{base, other}
	edges := []ClassedSemanticEdge{
		amendmentTestEdge(newer, base, newTime, false),
		amendmentTestEdge(older, base, oldTime, false),
		amendmentTestEdge(amendmentTestNode("retracted"), base, time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), true),
	}

	got := BundleAmendments(results, edges)
	if len(got) != len(results) {
		t.Fatalf("got %d bundles, want one per result (%d)", len(got), len(results))
	}
	if got[0].Base != base {
		t.Fatalf("base = %+v, want %+v", got[0].Base, base)
	}
	if len(got[0].Amendments) != 2 || got[0].Amendments[0] != older || got[0].Amendments[1] != newer {
		t.Fatalf("amendments = %+v, want oldest-to-newest [%+v %+v]", got[0].Amendments, older, newer)
	}
	if len(got[0].Receipts) != len(got[0].Amendments) {
		t.Fatalf("receipts = %d, amendments = %d; want index alignment", len(got[0].Receipts), len(got[0].Amendments))
	}
	if got[0].Receipts[0].Action != AuthorityActionAmendmentBundle {
		t.Fatalf("receipt action = %q, want %q", got[0].Receipts[0].Action, AuthorityActionAmendmentBundle)
	}
	if got[0].Receipts[0].Edges[0].Provenance.Actor != older.StableID || got[0].Receipts[1].Edges[0].Provenance.Actor != newer.StableID {
		t.Fatalf("receipt provenance = %+v, want actors %q then %q", got[0].Receipts, older.StableID, newer.StableID)
	}
	if got[1].Base != other || len(got[1].Amendments) != 0 || len(got[1].Receipts) != 0 {
		t.Fatalf("unamended result = %+v, want retained base with no amendments", got[1])
	}
}

func TestBundleAmendmentsFiltersRelationClassAndDirection(t *testing.T) {
	base := amendmentTestNode("base")
	valid := amendmentTestEdge(amendmentTestNode("valid"), base, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), false)
	wrongClass := valid
	wrongClass.Class = EdgeClassCitation
	wrongRelation := valid
	wrongRelation.RelationType = RelationSupersedes
	wrongDirection := valid
	wrongDirection.From, wrongDirection.To = base, amendmentTestNode("target")

	got := BundleAmendments([]NodeRef{base}, []ClassedSemanticEdge{valid, wrongClass, wrongRelation, wrongDirection})
	if len(got) != 1 || len(got[0].Amendments) != 1 || got[0].Amendments[0] != valid.From {
		t.Fatalf("filtered bundle = %+v, want only incoming semantic amends edge", got)
	}
}

func TestBundleAmendmentsDetachesReceiptMutableFields(t *testing.T) {
	base := amendmentTestNode("base")
	edge := amendmentTestEdge(amendmentTestNode("amendment"), base, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), false)
	validUntil := edge.ValidFrom.Add(time.Hour)
	edge.ValidUntil = &validUntil
	wantValidUntil := validUntil

	got := BundleAmendments([]NodeRef{base}, []ClassedSemanticEdge{edge})
	edge.Evidence[0] = "mutated input"
	*edge.ValidUntil = edge.ValidUntil.Add(time.Hour)

	claim := got[0].Receipts[0].Edges[0]
	if claim.Evidence[0] != "operator receipt" {
		t.Fatalf("receipt evidence aliases input: %+v", claim.Evidence)
	}
	if !claim.ValidUntil.Equal(wantValidUntil) {
		t.Fatalf("receipt validity aliases input: %v, want %v", claim.ValidUntil, wantValidUntil)
	}
	if claim.Provenance != edge.Provenance {
		t.Fatalf("receipt lost the authored claim's provenance: %+v vs %+v", claim.Provenance, edge.Provenance)
	}
}
