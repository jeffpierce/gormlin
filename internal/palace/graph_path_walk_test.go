package palace

import (
	"reflect"
	"testing"
)

type walkTestPolicy struct {
	budget  int
	allowed map[string]bool
}

func (p walkTestPolicy) walkable(relation string, direction EdgeDirection) bool {
	if p.allowed == nil {
		return true
	}
	return p.allowed[relation+"\x00"+string(direction)]
}

func (p walkTestPolicy) Walkable(relation string, direction EdgeDirection) bool {
	return p.walkable(relation, direction)
}

func (p walkTestPolicy) hopBudget() int { return p.budget }

func (p walkTestPolicy) HopBudget() int { return p.hopBudget() }

func walkTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func walkTestEdge(from, to NodeRef, relation string, class EdgeClass) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From: from, To: to, RelationType: relation,
			Evidence: []string{"edge:" + from.StableID + "->" + to.StableID},
		},
		Class: class,
	}
}

func TestWalkSemanticPathsFiltersRowsAndRetainsFullPaths(t *testing.T) {
	root := walkTestNode("root")
	middle := walkTestNode("middle")
	leaf := walkTestNode("leaf")
	blocked := walkTestNode("blocked")
	cited := walkTestNode("cited")
	active := walkTestEdge(root, middle, RelationRelatesTo, EdgeClassSemantic)
	second := walkTestEdge(middle, leaf, RelationSupersedes, EdgeClassSemantic)
	retracted := walkTestEdge(root, blocked, RelationRelatesTo, EdgeClassSemantic)
	retracted.Retracted = true
	// A stored citation row is walked since 2026-12-01 (Jeff: "no edges means
	// no graph"); only the retracted row stays out.
	citation := walkTestEdge(root, cited, RelationReferences, EdgeClassCitation)

	got, err := WalkSemanticPaths([]NodeRef{root}, []ClassedSemanticEdge{
		citation, retracted, second, active,
	}, walkTestPolicy{budget: 2}, 8, 8)
	if err != nil {
		t.Fatalf("WalkSemanticPaths: %v", err)
	}
	if got.VisitedNodes != 4 || len(got.Nodes) != 3 {
		t.Fatalf("visited/result = %d/%#v, want four visited nodes and three reached paths", got.VisitedNodes, got.Nodes)
	}
	if got.Nodes[0].Node != cited || got.Nodes[1].Node != middle || got.Nodes[2].Node != leaf {
		t.Fatalf("reached order = %#v, want cited, middle, then leaf", got.Nodes)
	}
	if got.Nodes[0].Path[0].Edge.Class != EdgeClassCitation {
		t.Fatalf("cited hop class = %v, want citation", got.Nodes[0].Path[0].Edge.Class)
	}
	if len(got.Nodes[2].Path) != 2 {
		t.Fatalf("leaf path = %#v, want two hops", got.Nodes[2].Path)
	}
	first, secondHop := got.Nodes[2].Path[0], got.Nodes[2].Path[1]
	if first.From != root || first.To != middle || first.Direction != EdgeDirectionOutgoing || first.RelationType != RelationRelatesTo {
		t.Fatalf("first hop = %#v", first)
	}
	if secondHop.From != middle || secondHop.To != leaf || secondHop.Direction != EdgeDirectionOutgoing || !reflect.DeepEqual(secondHop.Edge, second) {
		t.Fatalf("second hop = %#v, want authored edge identity retained", secondHop)
	}
	for _, node := range got.Nodes {
		if node.Node == blocked {
			t.Fatal("retracted edge reached blocked node")
		}
	}
	got.Nodes[1].Path[0].Edge.Evidence[0] = "mutated result"
	if active.Evidence[0] == "mutated result" {
		t.Fatal("path edge aliases input evidence")
	}
}

func TestWalkSemanticPathsUsesPolicyDirectionAndIncomingAuthorship(t *testing.T) {
	newer := walkTestNode("newer")
	older := walkTestNode("older")
	edge := walkTestEdge(newer, older, RelationSupersedes, EdgeClassSemantic)
	policy := walkTestPolicy{
		budget:  1,
		allowed: map[string]bool{RelationSupersedes + "\x00" + string(EdgeDirectionIncoming): true},
	}

	got, err := WalkSemanticPaths([]NodeRef{older}, []ClassedSemanticEdge{edge}, policy, 2, 2)
	if err != nil {
		t.Fatalf("WalkSemanticPaths: %v", err)
	}
	if len(got.Nodes) != 1 || len(got.Nodes[0].Path) != 1 {
		t.Fatalf("incoming walk = %#v, want one one-hop path", got.Nodes)
	}
	hop := got.Nodes[0].Path[0]
	if hop.From != older || hop.To != newer || hop.Direction != EdgeDirectionIncoming {
		t.Fatalf("incoming traversal hop = %#v", hop)
	}
	if hop.Edge.From != newer || hop.Edge.To != older {
		t.Fatalf("incoming hop rewrote authored edge: %#v", hop.Edge)
	}
}

func TestWalkSemanticPathsIsDeterministicAcrossInputOrder(t *testing.T) {
	root := walkTestNode("root")
	a := walkTestNode("a")
	b := walkTestNode("b")
	leaf := walkTestNode("leaf")
	edges := []ClassedSemanticEdge{
		walkTestEdge(root, b, RelationRelatesTo, EdgeClassSemantic),
		walkTestEdge(a, leaf, RelationSupersedes, EdgeClassSemantic),
		walkTestEdge(root, a, RelationRelatesTo, EdgeClassSemantic),
	}
	first, err := WalkSemanticPaths([]NodeRef{root}, edges, walkTestPolicy{budget: 2}, 8, 8)
	if err != nil {
		t.Fatalf("first walk: %v", err)
	}
	second, err := WalkSemanticPaths([]NodeRef{root, root}, []ClassedSemanticEdge{edges[1], edges[2], edges[0]}, walkTestPolicy{budget: 2}, 8, 8)
	if err != nil {
		t.Fatalf("second walk: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("input order changed walk:\nfirst=%#v\nsecond=%#v", first, second)
	}
	if got := []NodeRef{first.Nodes[0].Node, first.Nodes[1].Node, first.Nodes[2].Node}; !reflect.DeepEqual(got, []NodeRef{a, b, leaf}) {
		t.Fatalf("canonical frontier order = %#v, want a, b, leaf", got)
	}
}

func TestWalkSemanticPathsReportsFanoutVisitedAndHopCaps(t *testing.T) {
	root := walkTestNode("root")
	a, b, c := walkTestNode("a"), walkTestNode("b"), walkTestNode("c")
	grandchild := walkTestNode("grandchild")
	edges := []ClassedSemanticEdge{
		walkTestEdge(root, c, RelationRelatesTo, EdgeClassSemantic),
		walkTestEdge(root, b, RelationRelatesTo, EdgeClassSemantic),
		walkTestEdge(root, a, RelationRelatesTo, EdgeClassSemantic),
		walkTestEdge(a, grandchild, RelationSupersedes, EdgeClassSemantic),
	}
	got, err := WalkSemanticPaths([]NodeRef{root}, edges, walkTestPolicy{budget: 2}, 2, 2)
	if err != nil {
		t.Fatalf("capped walk: %v", err)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].Node != a || got.VisitedNodes != 2 {
		t.Fatalf("capped nodes/visited = %#v/%d, want only a and two visited", got.Nodes, got.VisitedNodes)
	}
	if len(got.CapHits) != 3 || got.CapHits[0].Kind != walkCapFanout || got.CapHits[0].Candidates != 3 || got.CapHits[0].Taken != 2 || got.CapHits[1].Kind != walkCapVisitedNode || got.CapHits[1].Candidates != 2 || got.CapHits[1].Taken != 1 || got.CapHits[2].Kind != walkCapVisitedNode || got.CapHits[2].At != a || got.CapHits[2].Candidates != 1 || got.CapHits[2].Taken != 0 {
		t.Fatalf("cap hits = %#v, want every fanout/visited drop including a's blocked child", got.CapHits)
	}

	hopLimited, err := WalkSemanticPaths([]NodeRef{root}, edges, walkTestPolicy{
		budget: 1,
		allowed: map[string]bool{
			RelationRelatesTo + "\x00" + string(EdgeDirectionOutgoing):  true,
			RelationSupersedes + "\x00" + string(EdgeDirectionOutgoing): true,
		},
	}, 8, 8)
	if err != nil {
		t.Fatalf("hop-limited walk: %v", err)
	}
	if len(hopLimited.CapHits) != 1 || hopLimited.CapHits[0].Kind != walkCapHopBudget || hopLimited.CapHits[0].At != a || hopLimited.CapHits[0].Candidates != 1 || hopLimited.CapHits[0].Taken != 0 {
		t.Fatalf("hop cap hit = %#v, want a's one candidate taken zero", hopLimited.CapHits)
	}
}

func TestWalkSemanticPathsRejectsInvalidBoundsAndPolicy(t *testing.T) {
	root := walkTestNode("root")
	edges := []ClassedSemanticEdge{walkTestEdge(root, walkTestNode("child"), RelationRelatesTo, EdgeClassSemantic)}
	tests := []struct {
		name            string
		policy          GraphWalkPolicy
		fanout, visited int
	}{
		{"nil policy", nil, 1, 1},
		{"negative fanout", walkTestPolicy{budget: 1}, -1, 1},
		{"negative visited", walkTestPolicy{budget: 1}, 1, -1},
		{"more than two hops", walkTestPolicy{budget: 3}, 1, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := WalkSemanticPaths([]NodeRef{root}, edges, test.policy, test.fanout, test.visited); err == nil {
				t.Fatal("invalid walk inputs were accepted")
			}
		})
	}
}
