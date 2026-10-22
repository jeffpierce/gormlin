package bridge

// route_palace_graph_context_test.go — W-native; no quarry provenance. Targeted
// regression support for gormlin.palace.graph.context.v1 and
// gormlin.palace.graph.expand.v1, at the value level and through the real Router.
//
// Same failure mode as route_palace_crosslink_test.go: the graph context service was
// built and reported at bring-up for a whole release with nothing on the wire able
// to reach it. What is asserted is that each verb reaches the service with the
// caller's request, that the reply's exact completeness answers and provenance
// survive the wire, and that an explicit zero cap survives as a zero — a cap this
// boundary defaulted would run the walk with a number the caller never chose.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingGraphContext struct {
	contextSeen  seam.PalaceGraphContextQuery
	expandSeen   seam.PalaceGraphExpandQuery
	contextHits  int
	expandHits   int
	contextError error
}

func (r *recordingGraphContext) GraphContext(_ context.Context,
	in seam.PalaceGraphContextQuery) (seam.PalaceGraphContextReply, error) {
	r.contextSeen, r.contextHits = in, r.contextHits+1
	if r.contextError != nil {
		return seam.PalaceGraphContextReply{}, r.contextError
	}
	return seam.PalaceGraphContextReply{Database: in.Database,
		Generation: seam.PalaceGraphGeneration{Database: in.Database, Sequence: 7,
			Digest: "digest-abc", GraphRevision: 12},
		Mode: "summary", Depth: 2, SeedIDs: in.SeedIDs, NodeCap: 31,
		Nodes:      []seam.PalaceGraphContextNode{{MemoryID: 4, Node: in.Database + "/memory/4", Summary: "s4"}},
		TotalEdges: 5, Truncated: true, OmittedNodes: 0, OmittedNodesLowerBound: true,
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true}, nil
}

func (r *recordingGraphContext) ExpandGraph(_ context.Context,
	in seam.PalaceGraphExpandQuery) (seam.PalaceGraphExpandReply, error) {
	r.expandSeen, r.expandHits = in, r.expandHits+1
	return seam.PalaceGraphExpandReply{Database: in.Database,
		Generation: seam.PalaceGraphGeneration{Database: in.Database, Sequence: 7,
			Digest: "digest-abc", GraphRevision: 12},
		Intent: "current", HopBudget: 2, SeedIDs: in.SeedIDs,
		CapHits: []seam.PalaceGraphExpandCapHit{{Kind: "fanout", At: in.Database + "/memory/4",
			Depth: 1, Candidates: 6, Taken: 0}},
		Decisions: []seam.PalaceGraphExpandDecision{{RelationType: "supersedes", Direction: "outgoing",
			Intent: "current", Walkable: false, ReasonCode: "exclusionary_relation",
			Reason: "current intent refuses an exclusionary relation"}},
		VisitedNodes: 1, LiftRefused: 2,
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true}, nil
}

func TestGraphContextRouteReachesTheServiceAndKeepsItsExactAnswers(t *testing.T) {
	service := &recordingGraphContext{}
	post := sendQuery(t, crosslinkDeps(nil, nil, service), SchemaPalaceGraphContext,
		map[string]any{"database": "witness", "seed_ids": []int{4, 9}, "depth": 2, "mode": "summary"})

	if service.contextHits != 1 {
		t.Fatalf("service calls = %d, want exactly one; the route did not reach the service", service.contextHits)
	}
	if service.contextSeen.Database != "witness" || service.contextSeen.Depth != 2 ||
		service.contextSeen.Mode != "summary" || len(service.contextSeen.SeedIDs) != 2 {
		t.Fatalf("decoded query = %#v, want the sent database, seeds, depth and mode", service.contextSeen)
	}
	reply, ok := replyInner(t, post).(seam.PalaceGraphContextReply)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceGraphContextReply", replyInner(t, post))
	}
	// NodeCap is reported so nobody re-derives it; Truncated is the only answer to
	// whether the result was complete; OmittedNodesLowerBound is what keeps a zero
	// OmittedNodes from being read as a total. All three must survive the wire.
	if reply.NodeCap != 31 || !reply.Truncated || !reply.OmittedNodesLowerBound {
		t.Fatalf("completeness answers lost: cap %d / truncated %v / lower bound %v",
			reply.NodeCap, reply.Truncated, reply.OmittedNodesLowerBound)
	}
	if reply.Generation.Sequence != 7 || reply.Generation.GraphRevision != 12 ||
		reply.Generation.Digest != "digest-abc" {
		t.Fatalf("provenance lost: %#v", reply.Generation)
	}
}

func TestGraphExpandRouteCarriesAnExplicitZeroCap(t *testing.T) {
	service := &recordingGraphContext{}
	post := sendQuery(t, crosslinkDeps(nil, nil, service), SchemaPalaceGraphExpand,
		map[string]any{"database": "witness", "seed_ids": []int{4}, "intent": "current",
			"fanout_cap": 0, "visited_node_cap": 5})

	if service.expandHits != 1 || service.contextHits != 0 {
		t.Fatalf("expand hits = %d, context hits = %d; expand must not reach the context arm",
			service.expandHits, service.contextHits)
	}
	// A zero cap is a valid instruction ("take nothing") and an absent cap is a
	// refusal, so the two must remain distinguishable at this boundary.
	if service.expandSeen.FanoutCap == nil || *service.expandSeen.FanoutCap != 0 {
		t.Fatalf("fanout_cap 0 did not arrive as an explicit zero: %#v", service.expandSeen.FanoutCap)
	}
	if service.expandSeen.VisitedNodeCap == nil || *service.expandSeen.VisitedNodeCap != 5 {
		t.Fatalf("visited_node_cap did not arrive: %#v", service.expandSeen.VisitedNodeCap)
	}
	reply, ok := replyInner(t, post).(seam.PalaceGraphExpandReply)
	if !ok {
		t.Fatalf("reply type = %T, want seam.PalaceGraphExpandReply", replyInner(t, post))
	}
	// An audit must see rejections and not only traversals, and a zero Taken at a cap
	// boundary is the meaningful case.
	if len(reply.Decisions) != 1 || reply.Decisions[0].ReasonCode != "exclusionary_relation" {
		t.Fatalf("admission decisions lost: %#v", reply.Decisions)
	}
	if len(reply.CapHits) != 1 || reply.CapHits[0].Candidates != 6 || reply.CapHits[0].Taken != 0 {
		t.Fatalf("cap hit lost its candidates/taken: %#v", reply.CapHits)
	}
	if reply.LiftRefused != 2 {
		t.Fatalf("lift_refused = %d, want the service's own 2", reply.LiftRefused)
	}
}

// An absent cap is forwarded as nil so the stage refuses it with its own typed
// cause. This boundary must not fill one in, and must not refuse on the stage's
// behalf.
func TestGraphExpandRouteForwardsAnAbsentCapWithoutDefaultingIt(t *testing.T) {
	service := &recordingGraphContext{}
	sendQuery(t, crosslinkDeps(nil, nil, service), SchemaPalaceGraphExpand,
		map[string]any{"database": "witness", "seed_ids": []int{4}})
	if service.expandHits != 1 {
		t.Fatalf("expand hits = %d, want one; the boundary refused a request the stage owns", service.expandHits)
	}
	if service.expandSeen.FanoutCap != nil || service.expandSeen.VisitedNodeCap != nil {
		t.Fatalf("this boundary defaulted a cap: %#v / %#v",
			service.expandSeen.FanoutCap, service.expandSeen.VisitedNodeCap)
	}
}

// One authority backs both verbs, so an unwired host refuses both — with
// capability-not-wired, never an empty neighborhood. "This host cannot read graph
// context" and "this memory has no neighbors" are opposite facts.
func TestUnwiredGraphContextRefusesBothVerbs(t *testing.T) {
	for _, schema := range []string{SchemaPalaceGraphContext, SchemaPalaceGraphExpand} {
		post := sendQuery(t, crosslinkDeps(nil, nil, nil), schema,
			map[string]any{"database": "witness", "seed_ids": []int{4}})
		cause := refusal(t, post)
		if cause.Code != seam.CodeRouteUnavailable || cause.CauseType != seam.RefusalCapabilityNotWired {
			t.Errorf("%s: refusal = %q / %q, want %q / %q", schema, cause.Code, cause.CauseType,
				seam.CodeRouteUnavailable, seam.RefusalCapabilityNotWired)
		}
		if cause.SchemaVersionSeen != schema {
			t.Errorf("%s: refusal names schema %q", schema, cause.SchemaVersionSeen)
		}
	}
}

// A service refusal keeps the producer's typed code. The stage owns the vocabulary
// for a stale Generation; this boundary must not relabel it as a dead transport.
func TestGraphContextRouteKeepsTheProducersTypedCode(t *testing.T) {
	service := &recordingGraphContext{contextError: seam.TypedError{Code: seam.CodeGenerationStale,
		Message: "The Palace graph generation is stale."}}
	post := sendQuery(t, crosslinkDeps(nil, nil, service), SchemaPalaceGraphContext,
		map[string]any{"database": "witness", "seed_ids": []int{4}})
	cause := refusal(t, post)
	if cause.Code != seam.CodeGenerationStale {
		t.Errorf("refusal code = %q, want the producer's %q", cause.Code, seam.CodeGenerationStale)
	}
	// generation-stale HAS a row in the code table, so the classification arrives
	// even though the Palace stage sets no CauseType of its own.
	if cause.CauseType != seam.RefusalGenerationStale {
		t.Errorf("cause_type = %q, want %q", cause.CauseType, seam.RefusalGenerationStale)
	}
}

// Both graph reads are queries and never commands: they acquire a View, retain
// nothing and own no bytes.
func TestGraphReadsAreQueriesAndNeverCommands(t *testing.T) {
	for _, schema := range []string{SchemaPalaceGraphContext, SchemaPalaceGraphExpand} {
		if !KnownSchema(KindQuery, schema) || !KnownSchema(KindReply, schema) {
			t.Errorf("%s is not registered as a query with a reply", schema)
		}
		if KnownSchema(KindCommand, schema) || KnownSchema(KindEvent, schema) {
			t.Errorf("%s is registered for a kind it is not: it is a query", schema)
		}
	}
}
