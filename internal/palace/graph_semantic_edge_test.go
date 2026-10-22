// ported from gormlin-app internal/palace/graph_semantic_edge_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; assertions unchanged.
package palace

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func validSemanticEdge() SemanticEdge {
	return SemanticEdge{
		From:         NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:301"},
		To:           NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:302"},
		RelationType: "supersedes",
		Provenance: Provenance{
			Source:    ProvenanceSourceAgent,
			Actor:     "agent:reviewer",
			CreatedAt: time.Date(2026, 8, 13, 17, 0, 0, 0, time.UTC),
		},
		Confidence: 0.75,
		Evidence:   []string{"memory:gormlin:301", "ticket:W3-17"},
		ValidFrom:  time.Date(2026, 8, 13, 17, 1, 0, 0, time.UTC),
	}
}

func TestNewSemanticEdgeValidationRejects(t *testing.T) {
	validUntil := time.Date(2026, 8, 14, 17, 1, 0, 0, time.UTC)
	valid := validSemanticEdge()
	if _, err := NewSemanticEdge(valid); err != nil {
		t.Fatalf("NewSemanticEdge rejected valid edge: %v", err)
	}
	cases := []struct {
		name string
		edit func(*SemanticEdge)
	}{
		{name: "zero from", edit: func(edge *SemanticEdge) { edge.From = NodeRef{} }},
		{name: "zero to", edit: func(edge *SemanticEdge) { edge.To = NodeRef{} }},
		{name: "negative confidence", edit: func(edge *SemanticEdge) { edge.Confidence = -0.01 }},
		{name: "confidence above one", edit: func(edge *SemanticEdge) { edge.Confidence = 1.01 }},
		{name: "nan confidence", edit: func(edge *SemanticEdge) { edge.Confidence = math.NaN() }},
		{name: "unknown provenance source", edit: func(edge *SemanticEdge) { edge.Provenance.Source = "human" }},
		{name: "missing valid from", edit: func(edge *SemanticEdge) { edge.ValidFrom = time.Time{} }},
		{name: "valid from after valid until", edit: func(edge *SemanticEdge) {
			edge.ValidUntil = &validUntil
			edge.ValidFrom = validUntil.Add(time.Nanosecond)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edge := valid
			tc.edit(&edge)
			if _, err := NewSemanticEdge(edge); err == nil {
				t.Fatalf("NewSemanticEdge accepted invalid edge: %+v", edge)
			}
		})
	}
}

func TestSemanticEdgeJSONRoundTripPreservesAllFields(t *testing.T) {
	edge := validSemanticEdge()
	validUntil := edge.ValidFrom.Add(24 * time.Hour)
	edge.ValidUntil = &validUntil
	edge.Retracted = true

	encoded, err := json.Marshal(edge)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, field := range []string{"from", "to", "relation_type", "provenance", "confidence", "evidence", "valid_from", "valid_until", "retracted"} {
		if !strings.Contains(string(encoded), `"`+field+`"`) {
			t.Errorf("JSON omitted field %q: %s", field, encoded)
		}
	}

	var decoded SemanticEdge
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, edge) {
		t.Fatalf("JSON round-trip changed edge:\n got: %+v\nwant: %+v", decoded, edge)
	}
}

func TestSemanticEdgeJSONPreservesZeroValues(t *testing.T) {
	edge := SemanticEdge{
		From:      NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:1"},
		To:        NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:2"},
		Evidence:  []string{},
		ValidFrom: time.Date(2026, 8, 13, 17, 0, 0, 0, time.UTC),
	}
	encoded, err := json.Marshal(edge)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"retracted":false`) || !strings.Contains(string(encoded), `"valid_until":null`) {
		t.Fatalf("JSON did not retain zero-valued fields: %s", encoded)
	}

	var decoded SemanticEdge
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded.Evidence == nil {
		t.Fatal("JSON converted an empty evidence list to nil")
	}
	if !reflect.DeepEqual(decoded, edge) {
		t.Fatalf("zero-value JSON round-trip changed edge:\n got: %+v\nwant: %+v", decoded, edge)
	}
}

func TestSemanticEdgeRetractionStateRoundTrips(t *testing.T) {
	edge := validSemanticEdge()
	edge.Retracted = true

	encoded, err := json.Marshal(edge)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded SemanticEdge
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !decoded.Retracted {
		t.Fatal("retracted state was not preserved")
	}

	edge.Retracted = false
	encoded, err = json.Marshal(edge)
	if err != nil {
		t.Fatalf("json.Marshal after retraction clear: %v", err)
	}
	if !strings.Contains(string(encoded), `"retracted":false`) {
		t.Fatalf("false retraction state was omitted: %s", encoded)
	}
}
