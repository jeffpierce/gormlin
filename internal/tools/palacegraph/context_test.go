package palacegraph

// context_test.go — W-native; no quarry provenance. Targeted regression support for
// the two read-only actions ruling 23 adds to palace_graph, at the value level and
// through the real Handler.
//
// What it protects is exactly what a consumer depends on and what a silent
// regression would take away without failing to compile:
//
//   - the actions reach the service with the caller's own request, including a ZERO
//     cap, which is a valid instruction and must stay distinguishable from an absent
//     one all the way down;
//   - the reply travels verbatim, with the completeness answers (node_cap,
//     truncated, omitted_nodes_lower_bound) and the provenance copied from the
//     reply's own Generation rather than recomputed;
//   - a nil context service degrades THESE TWO ACTIONS ONLY, with a typed
//     ERR-ROUTE-UNAVAILABLE cause and never a stub result, while query, link and
//     unlink keep working;
//   - the per-action field partition holds in both directions, so an accepted field
//     that does nothing cannot exist.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type stubGraphContext struct {
	contextSeen seam.PalaceGraphContextQuery
	expandSeen  seam.PalaceGraphExpandQuery
	contextHits int
	expandHits  int
	fail        error
}

func (s *stubGraphContext) GraphContext(_ context.Context,
	in seam.PalaceGraphContextQuery) (seam.PalaceGraphContextReply, error) {
	s.contextSeen, s.contextHits = in, s.contextHits+1
	if s.fail != nil {
		return seam.PalaceGraphContextReply{}, s.fail
	}
	return seam.PalaceGraphContextReply{
		Database: in.Database,
		Generation: seam.PalaceGraphGeneration{Database: in.Database, Sequence: 7,
			Digest: "digest-abc", GraphRevision: 12},
		Mode: "full", Depth: 2, SeedIDs: in.SeedIDs, NodeCap: 32,
		Nodes:      []seam.PalaceGraphContextNode{{MemoryID: 4, Node: in.Database + "/memory/4", Summary: "s4"}},
		Edges:      []seam.PalaceGraphContextEdge{{Source: 4, Target: 9, RelationType: "relates_to", Strength: 0.5}},
		TotalEdges: 3, Truncated: true, OmittedNodes: 0, OmittedNodesLowerBound: true,
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true,
	}, nil
}

func (s *stubGraphContext) ExpandGraph(_ context.Context,
	in seam.PalaceGraphExpandQuery) (seam.PalaceGraphExpandReply, error) {
	s.expandSeen, s.expandHits = in, s.expandHits+1
	if s.fail != nil {
		return seam.PalaceGraphExpandReply{}, s.fail
	}
	return seam.PalaceGraphExpandReply{
		Database: in.Database,
		Generation: seam.PalaceGraphGeneration{Database: in.Database, Sequence: 7,
			Digest: "digest-abc", GraphRevision: 12},
		Intent: "current", HopBudget: 2, FanoutCap: 0, VisitedNodeCap: 5, SeedIDs: in.SeedIDs,
		Decisions: []seam.PalaceGraphExpandDecision{{RelationType: "supersedes", Direction: "outgoing",
			Intent: "current", Walkable: false, HopBudget: 0,
			ReasonCode: "exclusionary_relation", Reason: "current intent refuses an exclusionary relation"}},
		CapHits:      []seam.PalaceGraphExpandCapHit{{Kind: "fanout", At: in.Database + "/memory/4", Depth: 1, Candidates: 6, Taken: 0}},
		VisitedNodes: 1, LiftRefused: 2,
		ObservedAt: "2026-09-22T00:00:00Z", UntrustedData: true,
	}, nil
}

type stubGraphQuery struct{ hits int }

func (s *stubGraphQuery) QueryGraph(_ context.Context,
	in seam.PalaceGraphQuery) (seam.PalaceGraphPage, error) {
	s.hits++
	return seam.PalaceGraphPage{Database: in.Database, Direction: in.Direction,
		Offset: in.Offset, Limit: in.Limit}, nil
}

type stubGraphMutation struct{ hits int }

func (s *stubGraphMutation) MutateGraph(_ context.Context,
	in seam.PalaceGraphMutation) (seam.PalaceGraphReceipt, error) {
	s.hits++
	return seam.PalaceGraphReceipt{Database: in.Database, CommandID: in.CommandID,
		Action: in.Action, SourceID: in.SourceID, TargetID: in.TargetID, GraphRevision: 13}, nil
}

func invoke(t *testing.T, ctxService seam.PalaceGraphContextService, args string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(&stubGraphQuery{}, &stubGraphMutation{}, ctxService)(context.Background(),
		tools.ToolCall{Arguments: json.RawMessage(args)})
}

func toolCode(t *testing.T, err error) seam.Code {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("error %v is not a palacegraph typed error", err)
	}
	return typed.Code
}

func TestContextActionCarriesTheRequestAndReturnsTheReplyVerbatim(t *testing.T) {
	stub := &stubGraphContext{}
	result, err := invoke(t, stub, `{"action":"context","database":"fixture","seed_ids":[4,9],"depth":2,"mode":"full"}`)
	if err != nil {
		t.Fatalf("context refused: %v", err)
	}
	if stub.contextHits != 1 {
		t.Fatalf("service calls = %d, want exactly one", stub.contextHits)
	}
	if stub.contextSeen.Database != "fixture" || stub.contextSeen.Depth != 2 ||
		stub.contextSeen.Mode != "full" || len(stub.contextSeen.SeedIDs) != 2 ||
		stub.contextSeen.SeedIDs[0] != 4 || stub.contextSeen.SeedIDs[1] != 9 {
		t.Fatalf("request not carried through: %+v", stub.contextSeen)
	}
	// The completeness answers and the provenance, copied and not recomputed.
	for _, want := range []string{
		`"node_cap":32`, `"truncated":true`, `"omitted_nodes_lower_bound":true`,
		`"total_edges":3`, `"untrusted_data":true`,
		`"provenance":{"database":"fixture","sequence":7,"digest":"digest-abc","graph_revision":12,"observed_at":"2026-09-22T00:00:00Z"}`,
	} {
		if !strings.Contains(result.Content, want) {
			t.Errorf("result is missing %s:\n%s", want, result.Content)
		}
	}
}

// depth and mode absent travel as zero and "", so the stage applies its own
// documented defaults (1 and summary). This leaf must not spell them a second time.
func TestContextDoesNotFillInDepthOrMode(t *testing.T) {
	stub := &stubGraphContext{}
	if _, err := invoke(t, stub, `{"action":"context","database":"fixture","seed_ids":[4]}`); err != nil {
		t.Fatalf("context refused: %v", err)
	}
	if stub.contextSeen.Depth != 0 || stub.contextSeen.Mode != "" {
		t.Fatalf("this leaf filled in a default: %+v", stub.contextSeen)
	}
}

func TestExpandActionCarriesBothCapsIncludingZeroAndReturnsDecisions(t *testing.T) {
	stub := &stubGraphContext{}
	result, err := invoke(t, stub,
		`{"action":"expand","database":"fixture","seed_ids":[4],"intent":"current","fanout_cap":0,"visited_node_cap":5}`)
	if err != nil {
		t.Fatalf("expand refused: %v", err)
	}
	if stub.expandHits != 1 {
		t.Fatalf("service calls = %d, want exactly one", stub.expandHits)
	}
	// A zero cap is an instruction ("take nothing"), not an absent one. If this
	// leaf ever normalized it away, the walk would silently run with a number the
	// caller never chose.
	if stub.expandSeen.FanoutCap == nil || *stub.expandSeen.FanoutCap != 0 {
		t.Fatalf("fanout_cap 0 did not reach the service as an explicit zero: %+v", stub.expandSeen.FanoutCap)
	}
	if stub.expandSeen.VisitedNodeCap == nil || *stub.expandSeen.VisitedNodeCap != 5 {
		t.Fatalf("visited_node_cap did not reach the service: %+v", stub.expandSeen.VisitedNodeCap)
	}
	if stub.expandSeen.Intent != "current" {
		t.Fatalf("intent = %q, want the caller's", stub.expandSeen.Intent)
	}
	for _, want := range []string{
		`"reason_code":"exclusionary_relation"`, `"walkable":false`,
		`"kind":"fanout"`, `"candidates":6`, `"taken":0`, `"lift_refused":2`,
		`"untrusted_data":true`, `"graph_revision":12`,
	} {
		if !strings.Contains(result.Content, want) {
			t.Errorf("result is missing %s:\n%s", want, result.Content)
		}
	}
}

// An absent cap is passed through as nil so the stage refuses it with its own
// typed cause. This leaf must not invent a default, and must not refuse on the
// stage's behalf with a message of its own.
func TestExpandPassesAnAbsentCapThroughWithoutDefaultingIt(t *testing.T) {
	stub := &stubGraphContext{}
	if _, err := invoke(t, stub, `{"action":"expand","database":"fixture","seed_ids":[4]}`); err != nil {
		t.Fatalf("expand refused at the leaf; the stage owns that refusal: %v", err)
	}
	if stub.expandSeen.FanoutCap != nil || stub.expandSeen.VisitedNodeCap != nil {
		t.Fatalf("this leaf defaulted a cap: %+v / %+v", stub.expandSeen.FanoutCap, stub.expandSeen.VisitedNodeCap)
	}
}

// The degradation rule: a nil context service refuses exactly these two actions,
// with a typed route-unavailable cause and no result body, and leaves the other
// three working. A stub reply here would be a fabricated neighborhood.
func TestNilContextServiceDegradesOnlyContextAndExpand(t *testing.T) {
	for _, args := range []string{
		`{"action":"context","database":"fixture","seed_ids":[4]}`,
		`{"action":"expand","database":"fixture","seed_ids":[4],"fanout_cap":1,"visited_node_cap":1}`,
	} {
		result, err := invoke(t, nil, args)
		if err == nil {
			t.Fatalf("%s: a nil context service produced a result: %s", args, result.Content)
		}
		if code := toolCode(t, err); code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %q, want %q", args, code, seam.CodeRouteUnavailable)
		}
		if result.Content != "" {
			t.Errorf("%s: a refusal carried a body: %s", args, result.Content)
		}
	}

	query := &stubGraphQuery{}
	mutation := &stubGraphMutation{}
	handler := Handler(query, mutation, nil)
	if _, err := handler(context.Background(), tools.ToolCall{
		Arguments: json.RawMessage(`{"action":"query","database":"fixture","memory_id":4}`)}); err != nil {
		t.Fatalf("query refused because the context service was nil: %v", err)
	}
	if _, err := handler(context.Background(), tools.ToolCall{
		Arguments: json.RawMessage(`{"action":"unlink","database":"fixture","command_id":"c1","source_id":4,"target_id":9,"relation_type":"relates_to","expected_revision":12}`)}); err != nil {
		t.Fatalf("unlink refused because the context service was nil: %v", err)
	}
	if query.hits != 1 || mutation.hits != 1 {
		t.Fatalf("query hits = %d, mutation hits = %d, want one each", query.hits, mutation.hits)
	}
}

// The field partition, both directions. Each action decodes into its own struct, so
// a field belonging to another action is an unknown field and is refused rather than
// accepted and ignored.
func TestActionsRefuseEachOthersFields(t *testing.T) {
	for name, args := range map[string]string{
		"seed_ids on query":     `{"action":"query","database":"fixture","memory_id":4,"seed_ids":[4]}`,
		"memory_id on context":  `{"action":"context","database":"fixture","seed_ids":[4],"memory_id":4}`,
		"limit on expand":       `{"action":"expand","database":"fixture","seed_ids":[4],"fanout_cap":1,"visited_node_cap":1,"limit":10}`,
		"depth on unlink":       `{"action":"unlink","database":"fixture","command_id":"c1","source_id":4,"target_id":9,"relation_type":"relates_to","expected_revision":12,"depth":2}`,
		"mode on context wrong": `{"action":"context","database":"fixture","seed_ids":[4],"strength":1}`,
		"trailing json":         `{"action":"context","database":"fixture","seed_ids":[4]} {"action":"context"}`,
	} {
		stub := &stubGraphContext{}
		_, err := invoke(t, stub, args)
		if err == nil {
			t.Errorf("%s: accepted a field that does nothing", name)
			continue
		}
		if code := toolCode(t, err); code != seam.CodeProtocolUnqualified {
			t.Errorf("%s: code = %q, want %q", name, code, seam.CodeProtocolUnqualified)
		}
		if stub.contextHits != 0 || stub.expandHits != 0 {
			t.Errorf("%s: the request reached the service", name)
		}
	}
}

// An unrecognized action is a refusal naming the five this family defines, not a
// fall-through into the mutation arm.
func TestUnknownActionNamesTheFiveActions(t *testing.T) {
	_, err := invoke(t, &stubGraphContext{}, `{"action":"neighbors","database":"fixture"}`)
	if err == nil {
		t.Fatal("an unknown action was accepted")
	}
	if !strings.Contains(err.Error(), "context") || !strings.Contains(err.Error(), "expand") {
		t.Errorf("refusal does not name the two new actions: %v", err)
	}
}

// A service refusal keeps the producer's typed code; this leaf never relabels it.
func TestServiceRefusalKeepsItsTypedCode(t *testing.T) {
	stub := &stubGraphContext{fail: seam.TypedError{Code: seam.CodeGenerationStale,
		Message: "The Palace graph generation is stale."}}
	_, err := invoke(t, stub, `{"action":"context","database":"fixture","seed_ids":[4]}`)
	if err == nil {
		t.Fatal("a stale-generation refusal was swallowed")
	}
	if code := toolCode(t, err); code != seam.CodeGenerationStale {
		t.Errorf("code = %q, want the producer's %q", code, seam.CodeGenerationStale)
	}
}
