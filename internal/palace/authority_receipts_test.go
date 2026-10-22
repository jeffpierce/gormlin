package palace

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func authReceiptTestEdge(from, to string) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         NodeRef{Namespace: "palace", Kind: "memory", StableID: from},
			To:           NodeRef{Namespace: "palace", Kind: "memory", StableID: to},
			RelationType: RelationSupersedes,
			Provenance: Provenance{
				Source:    ProvenanceSourceAgent,
				Actor:     "agent:authority-test",
				CreatedAt: time.Date(2026, 8, 13, 21, 0, 0, 0, time.UTC),
			},
			Confidence: 0.9,
			Evidence:   []string{"memory:" + from, "review:authority-test"},
			ValidFrom:  time.Date(2026, 8, 13, 21, 1, 0, 0, time.UTC),
		},
		Class: EdgeClassSemantic,
	}
}

func TestAuthorityReceiptActionVocabulary(t *testing.T) {
	want := []struct {
		action AuthorityReceiptAction
		wire   string
	}{
		{AuthorityActionSearchExclusion, "search_exclusion"},
		{AuthorityActionHeadSelection, "head_selection"},
		{AuthorityActionForkPresentation, "fork_presentation"},
		{AuthorityActionDuplicateCollapse, "duplicate_collapse"},
		{AuthorityActionAmendmentBundle, "amendment_bundle"},
		{AuthorityActionConflictBundle, "conflict_bundle"},
		{AuthorityActionLineageHop, "lineage_hop"},
		{AuthorityActionWriteFork, "write_fork"},
		{AuthorityActionGraphExpansion, "graph_expansion"},
	}

	seen := make(map[AuthorityReceiptAction]struct{}, len(want))
	for _, test := range want {
		if test.action != AuthorityReceiptAction(test.wire) {
			t.Errorf("action %q has wire value %q, want %q", test.action, test.action, test.wire)
		}
		if _, exists := seen[test.action]; exists {
			t.Errorf("action vocabulary contains duplicate %q", test.action)
		}
		seen[test.action] = struct{}{}
	}
}

func TestAuthorityReceiptCarriesCompleteClaimEdges(t *testing.T) {
	first := authReceiptTestEdge("gormlin:401", "gormlin:402")
	second := authReceiptTestEdge("gormlin:401", "gormlin:403")
	receipt := newAuthorityReceipt(
		AuthorityActionConflictBundle,
		nil,
		"bundled",
		"both claims describe the same unresolved subject",
		[]ClassedSemanticEdge{first, second},
	)

	if len(receipt.Edges) != 2 {
		t.Fatalf("receipt edges = %d, want 2", len(receipt.Edges))
	}
	for index, want := range []ClassedSemanticEdge{first, second} {
		got := receipt.Edges[index]
		if got.Provenance != want.Provenance {
			t.Errorf("edge %d provenance = %#v, want %#v", index, got.Provenance, want.Provenance)
		}
		if !reflect.DeepEqual(got.Evidence, want.Evidence) {
			t.Errorf("edge %d evidence = %v, want %v", index, got.Evidence, want.Evidence)
		}
		// The class travels with the claim: it is what distinguishes an
		// authored claim from a derived or suggested row.
		if got.Class != EdgeClassSemantic {
			t.Errorf("edge %d class = %v, want semantic", index, got.Class)
		}
	}

	// A receipt is data only: it must not alias the projection's source rows.
	first.Evidence[0] = "mutated input"
	if receipt.Edges[0].Evidence[0] == "mutated input" {
		t.Fatal("receipt edges alias the input claims")
	}
}

func TestAuthorityReceiptSubjectIsOptional(t *testing.T) {
	subject := NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:421"}
	withSubject := newAuthorityReceipt(AuthorityActionDuplicateCollapse, &subject, "collapsed", "", nil)
	got, ok := withSubject.SubjectNode()
	if !ok || got != subject {
		t.Fatalf("SubjectNode() = %#v, %v; want %#v, true", got, ok, subject)
	}

	// The stored subject is detached from the caller's variable.
	subject.StableID = "mutated"
	if again, _ := withSubject.SubjectNode(); again.StableID != "gormlin:421" {
		t.Fatalf("receipt subject aliases caller variable: %#v", again)
	}

	// A symmetric action has no subject, and must still encode.
	withoutSubject := newAuthorityReceipt(AuthorityActionConflictBundle, nil, "bundled", "", nil)
	if _, ok := withoutSubject.SubjectNode(); ok {
		t.Fatal("subjectless receipt reported a subject")
	}
	encoded, err := json.Marshal(withoutSubject)
	if err != nil {
		t.Fatalf("subjectless receipt does not encode: %v", err)
	}
	if strings.Contains(string(encoded), `"subject"`) {
		t.Fatalf("absent subject was encoded as a value: %s", encoded)
	}
}

func TestAuthorityReceiptJSONRoundTripPreservesDecisionAndClaims(t *testing.T) {
	subject := NodeRef{Namespace: "palace", Kind: "memory", StableID: "gormlin:411"}
	receipt := newAuthorityReceipt(
		AuthorityActionHeadSelection,
		&subject,
		"selected",
		"the selected claim is the current authority head",
		[]ClassedSemanticEdge{authReceiptTestEdge("gormlin:411", "gormlin:412")},
	)

	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, field := range []string{"action", "subject", "decision", "reason", "edges", "provenance", "evidence", "class"} {
		if !strings.Contains(string(encoded), `"`+field+`"`) {
			t.Errorf("JSON omitted field %q: %s", field, encoded)
		}
	}

	var decoded AuthorityReceipt
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(decoded, receipt) {
		t.Fatalf("JSON round-trip changed receipt:\n got: %#v\nwant: %#v", decoded, receipt)
	}
}
