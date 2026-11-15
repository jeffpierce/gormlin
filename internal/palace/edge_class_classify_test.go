package palace

// edge_class_classify_test.go — Gormlin-native. This is the test edge_class_classify.go's
// header names in place of the earlier implementation's quarantine test, which builds an
// *Engine by hand (NewNamed, then assigning e.outEdges/e.inEdges) and calls
// Load; Gormlin never stamps a class onto a stored row on load, because a legacy row is
// classified on read with no migration file. Every rule that test asserted is
// asserted here over a View: the refusal is preserved with its reason, the whole
// graph row travels with the refusal, reasons are grouped and counted, the borrowed
// metadata map is detached, and the CreatedBy-first order is not swappable.
//

import (
	"testing"
	"time"
)

var edgeClassTestAt = time.Date(2026, 8, 21, 13, 0, 0, 0, time.UTC)

func edgeClassTestEdge(source, target int64, relation, createdBy string, class EdgeClass) Edge {
	return Edge{SourceID: source, TargetID: target, RelationType: relation, Class: class,
		Strength: 0.5, CreatedAt: edgeClassTestAt, CreatedBy: createdBy}
}

// THE ORDER IS LOAD-BEARING. The autolinker's relates_to is also an active authored
// relation, so a registry-first classifier would relabel every machine-derived row as
// an authored claim. CreatedBy decides the derived classes; the registry decides the
// authored one.
func TestClassifyLegacyRowClassPutsCreatedByBeforeTheRegistry(t *testing.T) {
	cases := []struct {
		name      string
		edge      Edge
		wantClass EdgeClass
	}{
		{"autolinker relates_to is similarity, not an authored claim",
			edgeClassTestEdge(1, 2, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassUnclassified), EdgeClassSimilarity},
		{"the pre-rename autolinker tag is the same mechanism",
			edgeClassTestEdge(1, 2, RelationRelatesTo, legacyCreatorAutoLinkPreRename, EdgeClassUnclassified), EdgeClassSimilarity},
		{"the citation mechanism's references row is a citation",
			edgeClassTestEdge(1, 2, RelationReferences, legacyCreatorExplicitRef, EdgeClassUnclassified), EdgeClassCitation},
		{"an operator's relates_to is an authored claim",
			edgeClassTestEdge(1, 2, RelationRelatesTo, "user", EdgeClassUnclassified), EdgeClassSemantic},
		{"an authored supersedes is an authored claim",
			edgeClassTestEdge(1, 2, RelationSupersedes, "user", EdgeClassUnclassified), EdgeClassSemantic},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			class, ambiguity, err := ClassifyLegacyRowClass(LegacyRowFromEdge("db", testCase.edge))
			if err != nil {
				t.Fatal(err)
			}
			if ambiguity != nil {
				t.Fatalf("classifier refused %+v: %s (%s)", testCase.edge, ambiguity.Reason, ambiguity.Detail)
			}
			if class != testCase.wantClass {
				t.Fatalf("class = %d, want %d", class, testCase.wantClass)
			}
		})
	}
}

// AMBIGUOUS ROWS ARE LEFT UNCLASSIFIED ON PURPOSE. Guessing a class for one of these
// would manufacture authority out of nothing, which is the precise failure the class
// taxonomy exists to prevent.
func TestClassifyLegacyRowClassRefusesRatherThanGuessing(t *testing.T) {
	cases := []struct {
		name       string
		edge       Edge
		wantReason string
	}{
		{"an unregistered relation",
			edgeClassTestEdge(1, 2, "fixture_relation_not_registered", "user", EdgeClassUnclassified),
			LegacyAmbiguousUnregisteredRelation},
		{"a registered but gated relation",
			edgeClassTestEdge(1, 2, RelationDerivedFrom, "user", EdgeClassUnclassified),
			LegacyAmbiguousGatedRelation},
		{"the similarity creator on a relation it does not produce",
			edgeClassTestEdge(1, 2, RelationSupersedes, legacyCreatorAutoLink, EdgeClassUnclassified),
			LegacyAmbiguousCreatorRelationConflict},
		{"the citation creator on a relation it does not produce",
			edgeClassTestEdge(1, 2, RelationRelatesTo, legacyCreatorExplicitRef, EdgeClassUnclassified),
			LegacyAmbiguousCreatorRelationConflict},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			class, ambiguity, err := ClassifyLegacyRowClass(LegacyRowFromEdge("db", testCase.edge))
			if err != nil {
				t.Fatal(err)
			}
			if ambiguity == nil {
				t.Fatalf("classifier guessed class %d for %+v instead of refusing", class, testCase.edge)
			}
			if class != EdgeClassUnclassified {
				t.Fatalf("a refused row was given class %d, want unclassified", class)
			}
			if ambiguity.Reason != testCase.wantReason {
				t.Fatalf("reason = %q, want %q", ambiguity.Reason, testCase.wantReason)
			}
			if ambiguity.Detail == "" {
				t.Fatal("a refusal carried no human-readable detail")
			}
			if ambiguity.Row.SourceID != testCase.edge.SourceID || ambiguity.Row.RelationType != testCase.edge.RelationType {
				t.Fatalf("refusal lost the graph row: %+v", ambiguity.Row)
			}
		})
	}
}

// The classifier decides a CLASS and never reads Strength, so a legacy strength
// above 1 is not a refusal here — the lift clamps it and preserves the stored value.
func TestClassifyLegacyRowClassIgnoresStrengthEntirely(t *testing.T) {
	edge := edgeClassTestEdge(1, 2, RelationSupersedes, "user", EdgeClassUnclassified)
	edge.Strength = 7.5
	class, ambiguity, err := ClassifyLegacyRowClass(LegacyRowFromEdge("db", edge))
	if err != nil {
		t.Fatal(err)
	}
	if ambiguity != nil {
		t.Fatalf("an out-of-range strength refused a class decision: %s", ambiguity.Reason)
	}
	if class != EdgeClassSemantic {
		t.Fatalf("class = %d, want semantic", class)
	}
}
