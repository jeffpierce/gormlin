package palace

import (
	"strings"
	"testing"
)

func TestGraphExpansionPolicyFirstSetUsesRegistryClassification(t *testing.T) {
	policy := NewGraphExpansionPolicy(AuthorityIntentCurrent)
	wantClass := map[string]RelationClassification{
		RelationSupersedes:  RelationClassificationExclusionary,
		RelationAmends:      RelationClassificationAnnotative,
		RelationContradicts: RelationClassificationAnnotative,
		RelationDuplicateOf: RelationClassificationExclusionary,
		RelationRelatesTo:   RelationClassificationNeutral,
	}

	for relation, want := range wantClass {
		definition, err := LookupRelationType(relation)
		if err != nil {
			t.Fatalf("LookupRelationType(%q): %v", relation, err)
		}
		for _, direction := range []EdgeDirection{EdgeDirectionOutgoing, EdgeDirectionIncoming} {
			decision := policy.Decide(relation, direction)
			if decision.Classification != definition.Classification || decision.Classification != want {
				t.Errorf("%q %s classification = %q, want registry %q", relation, direction, decision.Classification, want)
			}
			if decision.HopBudget != walkMaxHops {
				t.Errorf("%q %s hop budget = %d, want %d", relation, direction, decision.HopBudget, walkMaxHops)
			}
			if decision.Reason == "" || decision.ReasonCode == "" {
				t.Errorf("%q %s has incomplete explanation: %#v", relation, direction, decision)
			}
		}
	}

	for _, relation := range []string{RelationSupersedes, RelationDuplicateOf} {
		for _, direction := range []EdgeDirection{EdgeDirectionOutgoing, EdgeDirectionIncoming} {
			decision := policy.Decide(relation, direction)
			if decision.Walkable {
				t.Errorf("current intent admitted exclusionary %q %s: %#v", relation, direction, decision)
			}
			if !strings.Contains(decision.Reason, "exclusionary") {
				t.Errorf("%q %s reason = %q, want registry classification explanation", relation, direction, decision.Reason)
			}
		}
	}
	for _, relation := range []string{RelationAmends, RelationContradicts, RelationRelatesTo} {
		for _, direction := range []EdgeDirection{EdgeDirectionOutgoing, EdgeDirectionIncoming} {
			if decision := policy.Decide(relation, direction); !decision.Walkable {
				t.Errorf("current intent rejected first-set %q %s: %#v", relation, direction, decision)
			}
		}
	}
}

func TestGraphExpansionPolicyHistoricalIntentAdmitsBothDirections(t *testing.T) {
	policy := NewGraphExpansionPolicy(AuthorityIntentHistorical)
	for _, relation := range []string{RelationSupersedes, RelationAmends, RelationContradicts, RelationDuplicateOf, RelationRelatesTo} {
		for _, direction := range []EdgeDirection{EdgeDirectionOutgoing, EdgeDirectionIncoming} {
			decision := policy.Decide(relation, direction)
			if !decision.Walkable {
				t.Errorf("historical intent rejected %q %s: %#v", relation, direction, decision)
			}
			if decision.HopBudget != walkMaxHops {
				t.Errorf("%q %s hop budget = %d, want %d", relation, direction, decision.HopBudget, walkMaxHops)
			}
		}
	}
}

func TestGraphExpansionPolicyFailsClosed(t *testing.T) {
	tests := []struct {
		name       string
		intent     AuthorityIntent
		relation   string
		direction  EdgeDirection
		wantReason string
	}{
		{name: "unknown relation", intent: AuthorityIntentCurrent, relation: "future_relation", direction: EdgeDirectionOutgoing, wantReason: "not registered"},
		{name: "gated relation", intent: AuthorityIntentCurrent, relation: RelationDerivedFrom, direction: EdgeDirectionOutgoing, wantReason: "gated second set"},
		{name: "invalid intent", intent: AuthorityIntent("future"), relation: RelationRelatesTo, direction: EdgeDirectionOutgoing, wantReason: "not recognized"},
		{name: "invalid direction", intent: AuthorityIntentCurrent, relation: RelationRelatesTo, direction: EdgeDirection("sideways"), wantReason: "not outgoing or incoming"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			decision := NewGraphExpansionPolicy(test.intent).Decide(test.relation, test.direction)
			if decision.Walkable {
				t.Fatalf("fail-open decision: %#v", decision)
			}
			if decision.Reason == "" || !strings.Contains(decision.Reason, test.wantReason) {
				t.Fatalf("reason = %q, want substring %q", decision.Reason, test.wantReason)
			}
		})
	}
}

func TestGraphExpansionPolicyImplementsBoundedWalkPolicy(t *testing.T) {
	root := walkTestNode("root")
	annotated := walkTestNode("annotated")
	stale := walkTestNode("stale")
	edges := []ClassedSemanticEdge{
		walkTestEdge(root, annotated, RelationAmends, EdgeClassSemantic),
		walkTestEdge(root, stale, RelationSupersedes, EdgeClassSemantic),
	}

	current, err := WalkSemanticPaths([]NodeRef{root}, edges, NewGraphExpansionPolicy(AuthorityIntentCurrent), 8, 8)
	if err != nil {
		t.Fatalf("current walk: %v", err)
	}
	if len(current.Nodes) != 1 || current.Nodes[0].Node != annotated {
		t.Fatalf("current walk nodes = %#v, want only annotative neighbor", current.Nodes)
	}

	historical, err := WalkSemanticPaths([]NodeRef{root}, edges, NewGraphExpansionPolicy(AuthorityIntentHistorical), 8, 8)
	if err != nil {
		t.Fatalf("historical walk: %v", err)
	}
	if len(historical.Nodes) != 2 {
		t.Fatalf("historical walk nodes = %#v, want both first-set neighbors", historical.Nodes)
	}
}

func TestGraphExpansionPolicyDecisionsAreCompleteAndOrdered(t *testing.T) {
	decisions := NewGraphExpansionPolicy(AuthorityIntentCurrent).Decisions()
	if len(decisions) != len(xpolRelationPolicies)*2 {
		t.Fatalf("decision count = %d, want %d", len(decisions), len(xpolRelationPolicies)*2)
	}
	for index, policy := range xpolRelationPolicies {
		outgoing := decisions[index*2]
		incoming := decisions[index*2+1]
		if outgoing.RelationType != policy.relation || incoming.RelationType != policy.relation {
			t.Fatalf("decision pair at %d = %#v/%#v, want relation %q", index, outgoing, incoming, policy.relation)
		}
		if outgoing.Direction != EdgeDirectionOutgoing || incoming.Direction != EdgeDirectionIncoming {
			t.Fatalf("decision directions at %d = %q/%q", index, outgoing.Direction, incoming.Direction)
		}
		if outgoing.Reason == "" || incoming.Reason == "" {
			t.Fatalf("decision pair at %d is unexplained: %#v/%#v", index, outgoing, incoming)
		}
	}
}
