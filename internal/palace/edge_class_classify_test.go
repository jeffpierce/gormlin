package palace

// edge_class_classify_test.go — W-native. This is the test edge_class_classify.go's
// header names in place of the quarry's edge_class_quarantine_test.go, which builds a
// quarry *Engine by hand (NewNamed, then assigning e.outEdges/e.inEdges) and calls
// Load; W never stamps a class onto a stored row on load, because ruling 13 makes it
// classify-on-read with no migration file. Every rule the quarry test asserted is
// asserted here over a View: the refusal is preserved with its reason, the whole
// graph row travels with the refusal, reasons are grouped and counted, the borrowed
// metadata map is detached, and the CreatedBy-first order is not swappable.
//
// authorityFakeView comes from authority_centering_test.go.

import (
	"context"
	"testing"
	"time"
)

var edgeClassTestAt = time.Date(2026, 8, 21, 13, 0, 0, 0, time.UTC)

func edgeClassTestEdge(source, target int64, relation, createdBy string, class EdgeClass) Edge {
	return Edge{SourceID: source, TargetID: target, RelationType: relation, Class: class,
		Strength: 0.5, CreatedAt: edgeClassTestAt, CreatedBy: createdBy}
}

func edgeClassTestView(edges ...Edge) *authorityFakeView {
	return &authorityFakeView{database: "quarantine",
		generation: Generation{Database: "quarantine", Sequence: 1, Digest: "digest"},
		edges:      edges}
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
			edgeClassTestEdge(1, 2, RelationRelatesTo, "jeff", EdgeClassUnclassified), EdgeClassSemantic},
		{"an authored supersedes is an authored claim",
			edgeClassTestEdge(1, 2, RelationSupersedes, "jeff", EdgeClassUnclassified), EdgeClassSemantic},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			class, ambiguity := ClassifyStoredEdgeClass("db", testCase.edge)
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
			edgeClassTestEdge(1, 2, "fixture_relation_not_registered", "jeff", EdgeClassUnclassified),
			LegacyAmbiguousUnregisteredRelation},
		{"a registered but gated relation",
			edgeClassTestEdge(1, 2, RelationDerivedFrom, "jeff", EdgeClassUnclassified),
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
			class, ambiguity := ClassifyStoredEdgeClass("db", testCase.edge)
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

// R22: the classifier decides a CLASS and never reads Strength, so a legacy strength
// above 1 is not a refusal here — the lift clamps it and preserves the stored value.
func TestClassifyLegacyRowClassIgnoresStrengthEntirely(t *testing.T) {
	edge := edgeClassTestEdge(1, 2, RelationSupersedes, "jeff", EdgeClassUnclassified)
	edge.Strength = 7.5
	class, ambiguity := ClassifyStoredEdgeClass("db", edge)
	if ambiguity != nil {
		t.Fatalf("an out-of-range strength refused a class decision: %s", ambiguity.Reason)
	}
	if class != EdgeClassSemantic {
		t.Fatalf("class = %d, want semantic", class)
	}
}

// The quarantine report walks the View once, counts what classify-on-read makes of
// every unclassified row, groups refusals by reason, and preserves each row's
// evidence. An already-classed row is never reconsidered.
func TestClassifyViewEdgeClassesReportsRefusalsAndClassifications(t *testing.T) {
	view := edgeClassTestView(
		edgeClassTestEdge(1, 2, "fixture_relation_not_registered", "jeff", EdgeClassUnclassified),
		edgeClassTestEdge(2, 3, RelationDerivedFrom, "jeff", EdgeClassUnclassified),
		edgeClassTestEdge(3, 4, RelationSupersedes, "jeff", EdgeClassUnclassified),
		edgeClassTestEdge(4, 5, RelationRelatesTo, legacyCreatorAutoLink, EdgeClassSimilarity),
	)
	report, err := ClassifyViewEdgeClasses(context.Background(), view)
	if err != nil {
		t.Fatalf("ClassifyViewEdgeClasses: %v", err)
	}
	if report.Database != "quarantine" || report.Generation != view.generation {
		t.Fatalf("report stamp = %s / %+v, want the view's own", report.Database, report.Generation)
	}
	if report.Unclassified != 3 {
		t.Fatalf("unclassified = %d, want the three zero-class rows only", report.Unclassified)
	}
	if report.Classified != 1 {
		t.Fatalf("classified = %d, want the one row classify-on-read could class", report.Classified)
	}
	if report.Refused != 2 || len(report.Rows) != 2 {
		t.Fatalf("refused = %d with %d rows, want 2 and 2", report.Refused, len(report.Rows))
	}
	if report.ByReason[LegacyAmbiguousUnregisteredRelation] != 1 ||
		report.ByReason[LegacyAmbiguousGatedRelation] != 1 {
		t.Fatalf("by reason = %+v, want one of each refusal", report.ByReason)
	}
	if report.Rows[0].Row.SourceID != 1 || report.Rows[1].Row.SourceID != 2 {
		t.Fatalf("rows are not in the total order: %+v", report.Rows)
	}
}

// A report that keeps a row must copy Edge.Metadata: the seam lends it read-only, and
// a caller must not be able to write into the snapshot through a refusal it was
// handed.
func TestClassifyViewEdgeClassesDetachesBorrowedMetadata(t *testing.T) {
	edge := edgeClassTestEdge(1, 2, "fixture_relation_not_registered", "jeff", EdgeClassUnclassified)
	edge.Metadata = map[string]interface{}{"note": "original"}
	report, err := ClassifyViewEdgeClasses(context.Background(), edgeClassTestView(edge))
	if err != nil {
		t.Fatalf("ClassifyViewEdgeClasses: %v", err)
	}
	if len(report.Rows) != 1 {
		t.Fatalf("rows = %+v, want one refusal", report.Rows)
	}
	report.Rows[0].Row.Metadata["note"] = "mutated through the report"
	if edge.Metadata["note"] != "original" {
		t.Fatal("the report aliased the snapshot's borrowed metadata map")
	}
}

// classify-on-read writes nothing, so two reads over one Generation agree exactly.
func TestClassifyViewEdgeClassesIsRepeatableAndWritesNothing(t *testing.T) {
	view := edgeClassTestView(
		edgeClassTestEdge(1, 2, "fixture_relation_not_registered", "jeff", EdgeClassUnclassified),
		edgeClassTestEdge(3, 4, RelationSupersedes, "jeff", EdgeClassUnclassified),
	)
	first, err := ClassifyViewEdgeClasses(context.Background(), view)
	if err != nil {
		t.Fatalf("first pass: %v", err)
	}
	second, err := ClassifyViewEdgeClasses(context.Background(), view)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if first.Unclassified != second.Unclassified || first.Refused != second.Refused ||
		first.Classified != second.Classified {
		t.Fatalf("two passes disagreed: %+v vs %+v", first, second)
	}
	for _, edge := range view.edges {
		if edge.Class != EdgeClassUnclassified {
			t.Fatalf("classify-on-read stamped a stored row: %+v", edge)
		}
	}
}
