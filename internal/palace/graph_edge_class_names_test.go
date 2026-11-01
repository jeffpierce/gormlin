// ported from gormlin-app internal/palace/graph_edge_class_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none to the four ported cases; assertions unchanged.
// divergences: R35 an additional TestEdgeClassUnclassified* set below covers
// W's real zero value, which the quarry's closed enum had no room for.
package palace

import (
	"encoding/json"
	"testing"
)

func TestEdgeClassRoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		class EdgeClass
		wire  string
	}{
		{name: "semantic", class: EdgeClassSemantic, wire: "semantic"},
		{name: "citation", class: EdgeClassCitation, wire: "citation"},
		{name: "similarity", class: EdgeClassSimilarity, wire: "similarity"},
		{name: "suggestion", class: EdgeClassSuggestion, wire: "suggestion"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseEdgeClass(tt.wire)
			if err != nil {
				t.Fatalf("ParseEdgeClass(%q): %v", tt.wire, err)
			}
			if got != tt.class {
				t.Fatalf("ParseEdgeClass(%q) = %v, want %v", tt.wire, got, tt.class)
			}
			if got.String() != tt.wire {
				t.Fatalf("String() = %q, want %q", got.String(), tt.wire)
			}

			roundTrip, err := ParseEdgeClass(got.String())
			if err != nil {
				t.Fatalf("ParseEdgeClass(String()) failed: %v", err)
			}
			if roundTrip != got {
				t.Fatalf("ParseEdgeClass(String()) = %v, want %v", roundTrip, got)
			}
		})
	}
}

func TestEdgeClassUnknownStringRejected(t *testing.T) {
	for _, raw := range []string{"", "claim", "SEMANTIC", "semantic ", "derived", "unknown"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseEdgeClass(raw); err == nil {
				t.Fatalf("ParseEdgeClass(%q) succeeded for unknown class", raw)
			}

			data, err := json.Marshal(raw)
			if err != nil {
				t.Fatalf("json.Marshal(%q): %v", raw, err)
			}
			var got EdgeClass
			if err := json.Unmarshal(data, &got); err == nil {
				t.Fatalf("json.Unmarshal(%s) succeeded for unknown class", data)
			}
		})
	}
}

func TestEdgeClassPredicates(t *testing.T) {
	tests := []struct {
		name         string
		class        EdgeClass
		wantDerived  bool
		wantWritable bool
	}{
		{name: "semantic", class: EdgeClassSemantic, wantDerived: false, wantWritable: true},
		{name: "citation", class: EdgeClassCitation, wantDerived: true, wantWritable: false},
		{name: "similarity", class: EdgeClassSimilarity, wantDerived: true, wantWritable: false},
		{name: "suggestion", class: EdgeClassSuggestion, wantDerived: false, wantWritable: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.class.IsDerived(); got != tt.wantDerived {
				t.Fatalf("IsDerived() = %v, want %v", got, tt.wantDerived)
			}
			if got := tt.class.IsWritableClaim(); got != tt.wantWritable {
				t.Fatalf("IsWritableClaim() = %v, want %v", got, tt.wantWritable)
			}
		})
	}
}

func TestEdgeClassJSONRepresentation(t *testing.T) {
	for _, tt := range []struct {
		class EdgeClass
		wire  string
	}{
		{class: EdgeClassSemantic, wire: `"semantic"`},
		{class: EdgeClassCitation, wire: `"citation"`},
		{class: EdgeClassSimilarity, wire: `"similarity"`},
		{class: EdgeClassSuggestion, wire: `"suggestion"`},
	} {
		data, err := json.Marshal(tt.class)
		if err != nil {
			t.Fatalf("json.Marshal(%v): %v", tt.class, err)
		}
		if string(data) != tt.wire {
			t.Fatalf("json.Marshal(%v) = %s, want %s", tt.class, data, tt.wire)
		}

		var got EdgeClass
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("json.Unmarshal(%s): %v", data, err)
		}
		if got != tt.class {
			t.Fatalf("JSON round trip = %v, want %v", got, tt.class)
		}
	}

	var got EdgeClass
	if err := json.Unmarshal([]byte(`3`), &got); err == nil {
		t.Fatal("json.Unmarshal(3) succeeded; numeric enum values are not stable wire values")
	}
}

// TestEdgeClassUnclassifiedIsARealValue covers W's divergence from the
// quarry: EdgeClassUnclassified (0) is a real, storable legacy value with
// its own canonical name, not an invalid enum member.
func TestEdgeClassUnclassifiedIsARealValue(t *testing.T) {
	if got := EdgeClassUnclassified.String(); got != "unclassified" {
		t.Fatalf("EdgeClassUnclassified.String() = %q, want %q", got, "unclassified")
	}
	parsed, err := ParseEdgeClass("unclassified")
	if err != nil || parsed != EdgeClassUnclassified {
		t.Fatalf("ParseEdgeClass(\"unclassified\") = %v, %v, want %v, nil", parsed, err, EdgeClassUnclassified)
	}
	if EdgeClassUnclassified.IsDerived() || EdgeClassUnclassified.IsWritableClaim() {
		t.Fatal("EdgeClassUnclassified must be neither derived nor a writable claim")
	}
	data, err := json.Marshal(EdgeClassUnclassified)
	if err != nil || string(data) != `"unclassified"` {
		t.Fatalf("json.Marshal(EdgeClassUnclassified) = %s, %v", data, err)
	}
}

// TestEdgeClassUnregisteredValueStaysVisible pins the open-enum rule: a
// numeric class outside the frozen five reports "class_99" for String and
// MarshalJSON (never an error, since it must remain visible in a read),
// but never parses back in from that label (never a decodable write).
func TestEdgeClassUnregisteredValueStaysVisible(t *testing.T) {
	unregistered := EdgeClass(99)
	if got := unregistered.String(); got != "class_99" {
		t.Fatalf("unregistered.String() = %q, want %q", got, "class_99")
	}
	data, err := json.Marshal(unregistered)
	if err != nil || string(data) != `"class_99"` {
		t.Fatalf("json.Marshal(unregistered class) = %s, %v, want \"class_99\", nil", data, err)
	}
	if unregistered.IsDerived() || unregistered.IsWritableClaim() {
		t.Fatal("an unregistered class must never be derived or a writable claim")
	}
}
