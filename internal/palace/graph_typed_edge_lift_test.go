// W-native; no quarry provenance. New tests for LiftStoredEdge, the type
// seam's identity bridge (contracts/catalog/palace-crosslink.v1.md "Type
// seam").
package palace

import (
	"math"
	"testing"
	"time"
)

func TestLiftStoredEdgeOrdinaryRow(t *testing.T) {
	created := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	edge := Edge{SourceID: 301, TargetID: 302, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
		Strength: 0.5, CreatedAt: created, CreatedBy: "palace.graph.mutate"}

	lifted, err := LiftStoredEdge("main", edge)
	if err != nil {
		t.Fatalf("LiftStoredEdge: %v", err)
	}
	if lifted.From != (NodeRef{Namespace: "main", Kind: "memory", StableID: "301"}) {
		t.Errorf("From = %+v", lifted.From)
	}
	if lifted.To != (NodeRef{Namespace: "main", Kind: "memory", StableID: "302"}) {
		t.Errorf("To = %+v", lifted.To)
	}
	if lifted.Class != EdgeClassSemantic {
		t.Errorf("Class = %v, want semantic", lifted.Class)
	}
	if lifted.Confidence != 0.5 || lifted.StoredStrength != 0.5 || lifted.Clamped {
		t.Errorf("Confidence/StoredStrength/Clamped = %v/%v/%v, want 0.5/0.5/false", lifted.Confidence, lifted.StoredStrength, lifted.Clamped)
	}
	if lifted.Provenance.Source != ProvenanceSourceOperator {
		t.Errorf("Provenance.Source = %q, want operator for a palace.* command path", lifted.Provenance.Source)
	}
	if lifted.ValidFrom != created || lifted.ValidUntil != nil || lifted.Retracted {
		t.Errorf("ValidFrom/ValidUntil/Retracted = %v/%v/%v", lifted.ValidFrom, lifted.ValidUntil, lifted.Retracted)
	}
	if err := lifted.SemanticEdge.Validate(); err != nil {
		t.Fatalf("lifted edge failed its own Validate: %v", err)
	}
}

// TestLiftStoredEdgeClampsStrengthAboveOne pins ruling 22: a stored strength
// above 1 lifts as confidence 1 with the exact stored value preserved,
// never refused.
func TestLiftStoredEdgeClampsStrengthAboveOne(t *testing.T) {
	edge := Edge{SourceID: 1, TargetID: 2, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
		Strength: 1.7, CreatedAt: time.Now().UTC(), CreatedBy: ""}

	lifted, err := LiftStoredEdge("main", edge)
	if err != nil {
		t.Fatalf("LiftStoredEdge rejected an out-of-range legacy strength: %v", err)
	}
	if lifted.Confidence != 1 {
		t.Errorf("Confidence = %v, want 1", lifted.Confidence)
	}
	if lifted.StoredStrength != 1.7 {
		t.Errorf("StoredStrength = %v, want the exact stored 1.7 preserved", lifted.StoredStrength)
	}
	if !lifted.Clamped {
		t.Error("Clamped = false, want true")
	}
	if lifted.Provenance.Source != ProvenanceSourceMigration {
		t.Errorf("Provenance.Source = %q, want migration for a non-palace.* creator", lifted.Provenance.Source)
	}
	if lifted.Provenance.Actor != liftNoCreatorActor {
		t.Errorf("Provenance.Actor = %q, want %q for an empty CreatedBy", lifted.Provenance.Actor, liftNoCreatorActor)
	}
}

func TestLiftStoredEdgeRefusesZeroCreatedAt(t *testing.T) {
	edge := Edge{SourceID: 1, TargetID: 2, RelationType: RelationRelatesTo, Class: EdgeClassSemantic, Strength: 1}
	if _, err := LiftStoredEdge("main", edge); err == nil {
		t.Fatal("LiftStoredEdge accepted a zero CreatedAt")
	}
}

func TestLiftStoredEdgeRefusesNonFiniteStrength(t *testing.T) {
	for _, strength := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		edge := Edge{SourceID: 1, TargetID: 2, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
			Strength: strength, CreatedAt: time.Now().UTC()}
		if _, err := LiftStoredEdge("main", edge); err == nil {
			t.Fatalf("LiftStoredEdge accepted non-finite strength %v", strength)
		}
	}
}

func TestLiftStoredEdgeRefusesNegativeStrength(t *testing.T) {
	edge := Edge{SourceID: 1, TargetID: 2, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
		Strength: -0.1, CreatedAt: time.Now().UTC()}
	if _, err := LiftStoredEdge("main", edge); err == nil {
		t.Fatal("LiftStoredEdge accepted a negative strength")
	}
}

func TestLiftStoredEdgeNativeCommandPathRecognition(t *testing.T) {
	tests := []struct {
		createdBy string
		wantOp    bool
	}{
		{createdBy: "palace.graph.mutate", wantOp: true},
		{createdBy: "palace.crosslink.mutate", wantOp: true},
		{createdBy: "auto", wantOp: false},
		{createdBy: "auto-ref", wantOp: false},
		{createdBy: "", wantOp: false},
	}
	for _, tt := range tests {
		edge := Edge{SourceID: 1, TargetID: 2, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
			Strength: 0.5, CreatedAt: time.Now().UTC(), CreatedBy: tt.createdBy}
		lifted, err := LiftStoredEdge("main", edge)
		if err != nil {
			t.Fatalf("LiftStoredEdge(%q): %v", tt.createdBy, err)
		}
		gotOp := lifted.Provenance.Source == ProvenanceSourceOperator
		if gotOp != tt.wantOp {
			t.Errorf("CreatedBy %q: Provenance.Source = %q, want operator=%v", tt.createdBy, lifted.Provenance.Source, tt.wantOp)
		}
		if lifted.Provenance.Source == ProvenanceSourceAgent {
			t.Errorf("CreatedBy %q: Provenance.Source must never be agent — no caller-supplied author is accepted at this boundary", tt.createdBy)
		}
	}
}
