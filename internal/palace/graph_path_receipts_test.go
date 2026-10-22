package palace

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func pathReceiptNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func pathReceiptEdge(from, to, relation string, class EdgeClass) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         pathReceiptNode(from),
			To:           pathReceiptNode(to),
			RelationType: relation,
			Provenance: Provenance{
				Source:    ProvenanceSourceAgent,
				Actor:     "agent:path-receipt-test",
				CreatedAt: time.Date(2026, 8, 13, 23, 0, 0, 0, time.UTC),
			},
			Confidence: 0.8,
			Evidence:   []string{"edge evidence"},
			ValidFrom:  time.Date(2026, 8, 13, 23, 1, 0, 0, time.UTC),
		},
		Class: class,
	}
}

func TestGraphPathReceiptCarriesCompleteOrderedPath(t *testing.T) {
	first := pathReceiptEdge("seed", "middle", RelationSupersedes, EdgeClassSemantic)
	second := pathReceiptEdge("neighbor", "middle", RelationReferences, EdgeClassCitation)
	input := pathrReceiptInput{
		Seed: pathReceiptNode("seed"),
		Hops: []pathrHop{
			{From: pathReceiptNode("seed"), To: pathReceiptNode("middle"), Direction: EdgeDirectionOutgoing, Edge: first},
			// The walk moves middle -> neighbor by following the authored
			// neighbor -> middle citation edge from its incoming side.
			{From: pathReceiptNode("middle"), To: pathReceiptNode("neighbor"), Direction: EdgeDirectionIncoming, Edge: second},
		},
		Decision: "admitted",
		Reason:   "hard lifecycle relation anchored the expansion",
		Admission: pathrAdmission{
			Basis:    pathrAdmissionHardLifecycle,
			Rule:     "active_lifecycle_relation",
			Evidence: []string{"supersedes:seed->middle", "references:neighbor->middle"},
		},
	}

	receipt, err := NewGraphPathReceipt(input)
	if err != nil {
		t.Fatalf("NewGraphPathReceipt: %v", err)
	}
	if err := receipt.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if receipt.Action != AuthorityActionGraphExpansion {
		t.Fatalf("action = %q, want %q", receipt.Action, AuthorityActionGraphExpansion)
	}
	if subject, ok := receipt.SubjectNode(); !ok || subject != pathReceiptNode("neighbor") {
		t.Fatalf("subject = %#v (ok=%v), want neighbor", receipt.Subject, ok)
	}
	if len(receipt.Hops) != 2 || len(receipt.Edges) != 2 || len(receipt.Nodes) != 2 {
		t.Fatalf("receipt path cardinalities = hops %d, edges %d, nodes %d; want 2/2/2", len(receipt.Hops), len(receipt.Edges), len(receipt.Nodes))
	}
	if receipt.Hops[0].Edge.RelationType != RelationSupersedes || receipt.Hops[0].Direction != EdgeDirectionOutgoing || receipt.Hops[0].Edge.Class != EdgeClassSemantic {
		t.Fatalf("first hop lost relation/direction/class: %+v", receipt.Hops[0])
	}
	if receipt.Hops[1].Edge.RelationType != RelationReferences || receipt.Hops[1].Direction != EdgeDirectionIncoming || receipt.Hops[1].Edge.Class != EdgeClassCitation {
		t.Fatalf("second hop lost relation/direction/class: %+v", receipt.Hops[1])
	}
	if receipt.Decision != input.Decision || receipt.Reason != input.Reason || !reflect.DeepEqual(receipt.Admission.Evidence, input.Admission.Evidence) {
		t.Fatalf("admission explanation was not retained: %+v", receipt)
	}
}

func TestGraphPathReceiptRejectsIncompleteOrInconsistentPath(t *testing.T) {
	a, b, c := pathReceiptNode("a"), pathReceiptNode("b"), pathReceiptNode("c")
	edge := pathReceiptEdge("a", "b", RelationRelatesTo, EdgeClassSemantic)
	base := pathrReceiptInput{
		Seed:     a,
		Hops:     []pathrHop{{From: a, To: b, Direction: EdgeDirectionOutgoing, Edge: edge}},
		Decision: "admitted", Reason: "independent query evidence",
		Admission: pathrAdmission{Basis: pathrAdmissionIndependentSoftEvidence, Rule: "passed_dense_floor", Evidence: []string{"dense_raw_cosine"}},
	}
	tests := []struct {
		name string
		edit func(*pathrReceiptInput)
		want string
	}{
		{"no hops", func(in *pathrReceiptInput) { in.Hops = nil }, "no hops"},
		{"gap", func(in *pathrReceiptInput) { in.Hops[0].From = c }, "starts at"},
		{"bad direction", func(in *pathrReceiptInput) { in.Hops[0].Direction = "sideways" }, "direction"},
		{"edge mismatch", func(in *pathrReceiptInput) { in.Hops[0].Edge.To = c }, "does not match"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := base
			input.Hops = append([]pathrHop(nil), base.Hops...)
			test.edit(&input)
			if _, err := NewGraphPathReceipt(input); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want text %q", err, test.want)
			}
		})
	}
}

func TestGraphPathReceiptRequiresAdmissionReasonAndSoftEvidence(t *testing.T) {
	node := pathReceiptNode("node")
	edge := pathReceiptEdge("seed", "node", RelationRelatesTo, EdgeClassSimilarity)
	base := pathrReceiptInput{
		Seed:     pathReceiptNode("seed"),
		Hops:     []pathrHop{{From: pathReceiptNode("seed"), To: node, Direction: EdgeDirectionOutgoing, Edge: edge}},
		Decision: "admitted", Reason: "query evidence admitted neighbor",
		Admission: pathrAdmission{Basis: pathrAdmissionIndependentSoftEvidence, Rule: "passed_bm25f_floor", Evidence: []string{"bm25f_score"}},
	}
	tests := []struct {
		name string
		edit func(*pathrReceiptInput)
		want string
	}{
		{"missing reason", func(in *pathrReceiptInput) { in.Reason = "" }, "admission reason"},
		{"missing rule", func(in *pathrReceiptInput) { in.Admission.Rule = "" }, "admission rule"},
		{"missing soft evidence", func(in *pathrReceiptInput) { in.Admission.Evidence = nil }, "soft evidence"},
		{"unknown basis", func(in *pathrReceiptInput) { in.Admission.Basis = "popularity" }, "basis"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := base
			input.Admission.Evidence = append([]string(nil), base.Admission.Evidence...)
			test.edit(&input)
			if _, err := NewGraphPathReceipt(input); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want text %q", err, test.want)
			}
		})
	}
}

func TestGraphPathReceiptDetachesClaimsAndRejectsPartialWireValues(t *testing.T) {
	edge := pathReceiptEdge("seed", "neighbor", RelationRelatesTo, EdgeClassSemantic)
	input := pathrReceiptInput{
		Seed:     pathReceiptNode("seed"),
		Hops:     []pathrHop{{From: pathReceiptNode("seed"), To: pathReceiptNode("neighbor"), Direction: EdgeDirectionOutgoing, Edge: edge}},
		Decision: "admitted", Reason: "independent evidence",
		Admission: pathrAdmission{Basis: pathrAdmissionIndependentSoftEvidence, Rule: "passed_exact_anchor", Evidence: []string{"anchor"}},
	}
	receipt, err := NewGraphPathReceipt(input)
	if err != nil {
		t.Fatalf("NewGraphPathReceipt: %v", err)
	}
	input.Hops[0].Edge.Evidence[0] = "mutated input"
	input.Admission.Evidence[0] = "mutated input"
	if receipt.Hops[0].Edge.Evidence[0] == "mutated input" || receipt.Edges[0].Evidence[0] == "mutated input" || receipt.Admission.Evidence[0] == "mutated input" {
		t.Fatal("receipt aliases mutable input evidence")
	}
	receipt.Hops = receipt.Hops[:0]
	if err := receipt.Validate(); err == nil {
		t.Fatal("Validate accepted a receipt with all hops removed")
	}
	if _, err := json.Marshal(receipt); err == nil {
		t.Fatal("MarshalJSON accepted a partial receipt")
	}
}

func TestGraphPathReceiptJSONRoundTrip(t *testing.T) {
	edge := pathReceiptEdge("seed", "neighbor", RelationRelatesTo, EdgeClassSemantic)
	receipt, err := NewGraphPathReceipt(pathrReceiptInput{
		Seed:     pathReceiptNode("seed"),
		Hops:     []pathrHop{{From: pathReceiptNode("seed"), To: pathReceiptNode("neighbor"), Direction: EdgeDirectionOutgoing, Edge: edge}},
		Decision: "admitted", Reason: "hard lifecycle rule",
		Admission: pathrAdmission{Basis: pathrAdmissionHardLifecycle, Rule: "active_relation", Evidence: []string{"relates_to"}},
	})
	if err != nil {
		t.Fatalf("NewGraphPathReceipt: %v", err)
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, field := range []string{"action", "seed", "subject", "hops", "edges", "class", "direction", "decision", "reason", "basis", "evidence"} {
		if !strings.Contains(string(encoded), `"`+field+`"`) {
			t.Errorf("JSON omitted %q: %s", field, encoded)
		}
	}
	var decoded GraphPathReceipt
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, receipt) {
		t.Fatalf("round-trip changed receipt:\n got: %#v\nwant: %#v", decoded, receipt)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatalf("decode wire fixture: %v", err)
	}
	delete(wire, "hops")
	partial, err := json.Marshal(wire)
	if err != nil {
		t.Fatalf("encode partial wire fixture: %v", err)
	}
	if err := json.Unmarshal(partial, &GraphPathReceipt{}); err == nil {
		t.Fatal("UnmarshalJSON accepted a receipt with missing hops")
	}
}
