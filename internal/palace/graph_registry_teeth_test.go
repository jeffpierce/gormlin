// ported from gormlin-app internal/palace/graph_registry_teeth_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; assertions unchanged.
package palace

import "testing"

// TestRelationRegistryRatifiedClassification pins the operator ruling that
// controls the first-set relation types. The registry is the policy surface;
// projections must not reconstruct this classification from relation names.
func TestRelationRegistryRatifiedClassification(t *testing.T) {
	// RULING VERBATIM:
	// EXCLUSIONARY = supersedes, duplicate_of (target leaves the search
	// candidate pool); ANNOTATIVE = amends (base stays live, bundled),
	// contradicts (both sides live, conflict bundle, never pick a winner);
	// NEUTRAL = relates_to.
	tests := []struct {
		relation       string
		classification RelationClassification
	}{
		{relation: RelationSupersedes, classification: RelationClassificationExclusionary},
		{relation: RelationDuplicateOf, classification: RelationClassificationExclusionary},
		{relation: RelationAmends, classification: RelationClassificationAnnotative},
		{relation: RelationContradicts, classification: RelationClassificationAnnotative},
		{relation: RelationRelatesTo, classification: RelationClassificationNeutral},
	}

	for _, test := range tests {
		t.Run(test.relation, func(t *testing.T) {
			definition, err := LookupRelationType(test.relation)
			if err != nil {
				t.Fatalf("LookupRelationType(%q): %v", test.relation, err)
			}
			if definition.Classification != test.classification {
				t.Fatalf("%q classification = %q, want %q", test.relation, definition.Classification, test.classification)
			}
		})
	}
}
