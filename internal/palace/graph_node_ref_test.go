// ported from gormlin-app internal/palace/graph_node_ref_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim with its assertions unchanged.
package palace

import (
	"encoding/json"
	"testing"
)

func TestNodeRefStringRoundTrip(t *testing.T) {
	ref, err := NewNodeRef("palace", "memory", "gormlin:301")
	if err != nil {
		t.Fatalf("NewNodeRef failed: %v", err)
	}

	const wantString = "palace/memory/gormlin:301"
	if got := ref.String(); got != wantString {
		t.Fatalf("NodeRef.String() = %q, want %q", got, wantString)
	}

	parsed, err := ParseNodeRef(wantString)
	if err != nil {
		t.Fatalf("ParseNodeRef failed: %v", err)
	}
	if parsed != ref {
		t.Fatalf("ParseNodeRef(%q) = %+v, want %+v", wantString, parsed, ref)
	}
	if parsed.String() != wantString {
		t.Fatalf("parsed NodeRef.String() = %q, want %q", parsed.String(), wantString)
	}

	refs := map[NodeRef]string{ref: "present"}
	if got := refs[parsed]; got != "present" {
		t.Fatalf("equal NodeRef was not usable as a map key: got %q", got)
	}
}

func TestNodeRefValidationRejectsEmptyAndReservedParts(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		kind      string
		stableID  string
	}{
		{name: "empty namespace", namespace: "", kind: "memory", stableID: "gormlin:301"},
		{name: "empty kind", namespace: "palace", kind: "", stableID: "gormlin:301"},
		{name: "empty stable id", namespace: "palace", kind: "memory", stableID: ""},
		{name: "separator in namespace", namespace: "palace/more", kind: "memory", stableID: "gormlin:301"},
		{name: "separator in kind", namespace: "palace", kind: "memory/node", stableID: "gormlin:301"},
		{name: "separator in stable id", namespace: "palace", kind: "memory", stableID: "gormlin/301"},
		{name: "control character", namespace: "palace", kind: "memory\nnode", stableID: "gormlin:301"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewNodeRef(test.namespace, test.kind, test.stableID); err == nil {
				t.Fatal("NewNodeRef accepted an invalid part")
			}
		})
	}

	for _, value := range []string{"", "palace/memory", "palace/memory/gormlin:301/extra", "palace//gormlin:301"} {
		if _, err := ParseNodeRef(value); err == nil {
			t.Errorf("ParseNodeRef(%q) accepted an invalid string", value)
		}
	}
}

func TestNodeRefJSONStableAndValidated(t *testing.T) {
	ref, err := NewNodeRef("palace", "memory", "gormlin:301")
	if err != nil {
		t.Fatalf("NewNodeRef failed: %v", err)
	}

	data, err := json.Marshal(ref)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	const wantJSON = `{"namespace":"palace","kind":"memory","stable_id":"gormlin:301"}`
	if string(data) != wantJSON {
		t.Fatalf("json.Marshal(NodeRef) = %s, want %s", data, wantJSON)
	}

	var decoded NodeRef
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if decoded != ref {
		t.Fatalf("decoded NodeRef = %+v, want %+v", decoded, ref)
	}

	var invalid NodeRef
	if err := json.Unmarshal([]byte(`{"namespace":"palace","kind":"memory/node","stable_id":"gormlin:301"}`), &invalid); err == nil {
		t.Fatal("json.Unmarshal accepted a NodeRef with a reserved separator")
	}
}
