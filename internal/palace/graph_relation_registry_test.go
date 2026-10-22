// ported from gormlin-app internal/palace/graph_relation_registry_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; assertions unchanged.
package palace

import (
	"reflect"
	"strings"
	"testing"
)

func TestLookupRelationTypeActiveRows(t *testing.T) {
	tests := []struct {
		relation       string
		direction      RelationDirection
		inverse        string
		symmetric      bool
		classification RelationClassification
	}{
		{RelationSupersedes, RelationDirectionDirected, "superseded_by", false, RelationClassificationExclusionary},
		{RelationAmends, RelationDirectionDirected, "amended_by", false, RelationClassificationAnnotative},
		{RelationContradicts, RelationDirectionSymmetric, "", true, RelationClassificationAnnotative},
		{RelationDuplicateOf, RelationDirectionDirected, "has_duplicate", false, RelationClassificationExclusionary},
		{RelationRelatesTo, RelationDirectionSymmetric, "", true, RelationClassificationNeutral},
	}

	for _, test := range tests {
		t.Run(test.relation, func(t *testing.T) {
			definition, err := LookupRelationType(test.relation)
			if err != nil {
				t.Fatalf("LookupRelationType(%q): %v", test.relation, err)
			}
			if definition.Direction != test.direction {
				t.Errorf("direction = %q, want %q", definition.Direction, test.direction)
			}
			if definition.Inverse != test.inverse {
				t.Errorf("inverse = %q, want %q", definition.Inverse, test.inverse)
			}
			if definition.Symmetric != test.symmetric {
				t.Errorf("symmetric = %t, want %t", definition.Symmetric, test.symmetric)
			}
			if definition.Classification != test.classification {
				t.Errorf("classification = %q, want %q", definition.Classification, test.classification)
			}
			if definition.Status != RelationStatusActive {
				t.Errorf("status = %q, want %q", definition.Status, RelationStatusActive)
			}
			if strings.TrimSpace(definition.QueryBehavior) == "" {
				t.Error("query behavior note is empty")
			}
		})
	}
}

func TestRelationTypeRegistryGatedRows(t *testing.T) {
	want := []string{
		RelationDerivedFrom,
		RelationImplements,
		RelationDependsOn,
		RelationResolves,
		RelationCausedBy,
		RelationPartOf,
	}

	if got := GatedRelationTypes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("GatedRelationTypes() = %v, want %v", got, want)
	}
	for _, relation := range want {
		definition, err := LookupRelationType(relation)
		if err != nil {
			t.Fatalf("LookupRelationType(%q): %v", relation, err)
		}
		if definition.Status != RelationStatusInactive {
			t.Errorf("%q status = %q, want %q", relation, definition.Status, RelationStatusInactive)
		}
		if definition.Direction != RelationDirectionDirected {
			t.Errorf("%q direction = %q, want %q", relation, definition.Direction, RelationDirectionDirected)
		}
		if definition.Symmetric {
			t.Errorf("%q is marked symmetric", relation)
		}
		if definition.Inverse == "" {
			t.Errorf("%q has no inverse presentation name", relation)
		}
	}
}

func TestRelationTypeRegistryActiveEnumerationIsStable(t *testing.T) {
	want := []string{
		RelationSupersedes,
		RelationAmends,
		RelationContradicts,
		RelationDuplicateOf,
		RelationRelatesTo,
	}

	first := ActiveRelationTypes()
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("ActiveRelationTypes() = %v, want %v", first, want)
	}
	first[0] = "changed"
	if second := ActiveRelationTypes(); !reflect.DeepEqual(second, want) {
		t.Fatalf("ActiveRelationTypes() after caller mutation = %v, want %v", second, want)
	}
}

func TestLookupRelationTypeUnknown(t *testing.T) {
	definition, err := LookupRelationType("not_a_relation")
	if err == nil {
		t.Fatal("LookupRelationType(\"not_a_relation\") returned nil error")
	}
	if definition != (RelationTypeDefinition{}) {
		t.Errorf("unknown lookup returned %#v, want zero value", definition)
	}
	if !strings.Contains(err.Error(), "unknown relation type") {
		t.Errorf("error = %q, want unknown relation type", err)
	}
}

func TestRelationTypeRegistrySymmetricRowsHaveNoInverse(t *testing.T) {
	for _, relation := range []string{RelationContradicts, RelationRelatesTo} {
		definition, err := LookupRelationType(relation)
		if err != nil {
			t.Fatalf("LookupRelationType(%q): %v", relation, err)
		}
		if !definition.Symmetric || definition.Direction != RelationDirectionSymmetric {
			t.Errorf("%q = %#v, want symmetric direction", relation, definition)
		}
		if definition.Inverse != "" {
			t.Errorf("%q inverse = %q, want empty", relation, definition.Inverse)
		}
	}
}
