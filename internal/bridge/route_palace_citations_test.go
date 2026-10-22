package bridge

// route_palace_citations_test.go — the citations bridge query, tested at the ROUTE so
// what is asserted is what a page actually receives.
//
// W-native; no quarry provenance. The quarry had no bridge verb for this contract.
//
// It also holds the SHARED HELPERS for its sibling route_palace_bootstrap_test.go —
// the two recording services and the two Deps builders — because the two routes landed
// in one step, drive the same sendQuery/replyInner/recallRefusal harness, and their
// tests began as one file that CLAUDE.md's 300-line bound then split by contract.
//
// docs/claude-code-palace-2f-result-2026-09-22.md records what makes these assertions
// worth having: "entirely unwired: no tool family, no bridge route, no
// composition-root caller".
//
// Four things are protected here and deliberately nothing else:
//
//   - the ONE schema reaches the one service method with each of its four actions, and
//     the reply is the projection's own value (asserted on the seam type, not on a
//     re-marshalled shape);
//   - a NIL projection is capability-not-wired with a cause_type, never zero postings —
//     which would read as "nothing cites this memory";
//   - every DECODE refusal this boundary owns is malformed-request with a cause_type,
//     and none of them reaches the projection;
//   - a projection refusal keeps its own typed code and classification rather than
//     being reclassified at the edge.
//
// It asserts nothing about the scope bound, the page bound, the reference grammar or
// the resolved/dangling/out_of_scope classification: those are internal/palace's under
// contracts/catalog/palace-citations.v1.md, and a second assertion here would be a
// second definition.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recordingBridgeCitations struct {
	calls    int
	seen     seam.PalaceCitationsQuery
	failWith error
}

func (r *recordingBridgeCitations) QueryCitations(_ context.Context,
	in seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	r.calls, r.seen = r.calls+1, in
	if r.failWith != nil {
		return seam.PalaceCitationsReply{}, r.failWith
	}
	return seam.PalaceCitationsReply{Action: in.Action, Scope: in.Databases,
		Freshness: "stamped", VisibleTotal: 4, UntrustedData: true,
		Generations: []seam.PalaceCitationsGeneration{{Database: "prime", Sequence: 41, Digest: "3f9a1c7b"}},
	}, nil
}

type recordingBridgeBootstrap struct {
	calls    int
	seen     seam.PalaceBootstrapRequest
	failWith error
}

func (r *recordingBridgeBootstrap) Bootstrap(_ context.Context,
	in seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	r.calls, r.seen = r.calls+1, in
	if r.failWith != nil {
		return seam.PalaceBootstrapResponse{}, r.failWith
	}
	response := seam.PalaceBootstrapResponse{ConfigRevision: 41, Complete: true}
	if in.Scope != nil {
		response.Scope = *in.Scope
	}
	return response, nil
}

func palaceCitationsDeps(citations seam.PalaceCitationsService) Deps {
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
			PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:           NewLanes(DefaultLaneConfig(), nil),
		PalaceCitations: citations,
	}
}

func palaceBootstrapDeps(bootstrap seam.PalaceBootstrapService) Deps {
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
			PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:           NewLanes(DefaultLaneConfig(), nil),
		PalaceBootstrap: bootstrap,
	}
}

// The one citations schema carries all four actions, and each reaches the one service
// method with its own action string — the route dispatches nothing, which is why the
// unknown-action refusal stays the projection's.
func TestCitationsQueryReachesTheProjectionForEveryAction(t *testing.T) {
	for _, action := range []string{"forward", "backlinks", "stats", "drift"} {
		service := &recordingBridgeCitations{}
		payload := map[string]any{"action": action, "databases": []string{"prime", "handoff"}}
		if action == "forward" || action == "backlinks" {
			payload["database"], payload["memory_id"] = "prime", 164
		}
		post := sendQuery(t, palaceCitationsDeps(service), SchemaPalaceCitationsQuery, payload)
		if service.calls != 1 {
			t.Fatalf("%s: service calls = %d, want 1", action, service.calls)
		}
		if service.seen.Action != action {
			t.Fatalf("%s: the projection received action %q", action, service.seen.Action)
		}
		if len(service.seen.Databases) != 2 || service.seen.Databases[0] != "prime" {
			t.Fatalf("%s: scope reached the projection as %v", action, service.seen.Databases)
		}
		reply, ok := replyInner(t, post).(seam.PalaceCitationsReply)
		if !ok {
			t.Fatalf("%s: reply type = %T, want seam.PalaceCitationsReply", action, replyInner(t, post))
		}
		if reply.Action != action || reply.VisibleTotal != 4 || !reply.UntrustedData {
			t.Fatalf("%s: reply came back as %+v", action, reply)
		}
	}
}

// A NIL projection is capability-not-wired, not an empty posting set. "An empty
// success is distinct from unavailable"; an unwired host is the same mistake one level
// out, so it must not render as zero postings.
func TestCitationsRouteClassifiesAnUnwiredComposition(t *testing.T) {
	post := sendQuery(t, palaceCitationsDeps(nil), SchemaPalaceCitationsQuery,
		map[string]any{"action": "stats", "databases": []string{"prime"}})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeRouteUnavailable)
	}
	if payload.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("cause_type = %q, want %q", payload.CauseType, seam.RefusalCapabilityNotWired)
	}
}

// Every decode refusal this boundary owns is malformed-request with a cause_type, and
// none of them reaches the projection.
func TestCitationsRouteClassifiesItsDecodeRefusals(t *testing.T) {
	for _, row := range []struct {
		name    string
		payload map[string]any
	}{
		{"unknown field", map[string]any{"action": "stats", "databases": []string{"prime"}, "nope": 1}},
		{"wrong type for databases", map[string]any{"action": "stats", "databases": "prime"}},
		{"wrong type for memory_id", map[string]any{"action": "forward", "databases": []string{"prime"},
			"database": "prime", "memory_id": "164"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			service := &recordingBridgeCitations{}
			post := sendQuery(t, palaceCitationsDeps(service), SchemaPalaceCitationsQuery, row.payload)
			payload := recallRefusal(t, post)
			if service.calls != 0 {
				t.Errorf("a refused request reached the projection %d time(s)", service.calls)
			}
			if payload.Code != seam.CodeProtocolUnqualified {
				t.Errorf("code = %q, want %q", payload.Code, seam.CodeProtocolUnqualified)
			}
			if payload.CauseType != seam.RefusalMalformedRequest {
				t.Errorf("cause_type = %q, want %q", payload.CauseType, seam.RefusalMalformedRequest)
			}
		})
	}
}

// A PROJECTION refusal keeps its own typed code and its own classification. The edge
// classifies only what it decided, so projection_unavailable does not arrive dressed
// as a malformed request.
func TestCitationsRouteKeepsTheProjectionsOwnRefusal(t *testing.T) {
	service := &recordingBridgeCitations{failWith: seam.TypedError{
		Code:            seam.CodeRouteUnavailable,
		Message:         "The Palace citation projection is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.citations", Type: "projection_unavailable"},
		CauseType:       seam.RefusalDependencyUnavailable,
	}}
	post := sendQuery(t, palaceCitationsDeps(service), SchemaPalaceCitationsQuery,
		map[string]any{"action": "stats", "databases": []string{"prime"}})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeRouteUnavailable)
	}
	if payload.CauseType != seam.RefusalDependencyUnavailable {
		t.Fatalf("cause_type = %q, want the projection's own %q",
			payload.CauseType, seam.RefusalDependencyUnavailable)
	}
}
