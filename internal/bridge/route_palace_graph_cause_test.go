package bridge

// route_palace_graph_cause_test.go — the regression for
// route_palace_graph.go's own two refusals, which
// docs/claude-code-palace-2f-result-2026-09-22.md records as an open gap against
// exactly those two lines: "route_palace_graph.go:61,69: swap replyError for
// replyErrorCause (RefusalCapabilityNotWired / RefusalMalformedRequest), mirroring
// route_palace_crosslink.go."
//
// W-native; no quarry provenance. The quarry had no bridge refusal vocabulary.
//
// Named split of the graph route's tests at the refusal boundary, for CLAUDE.md's
// 300-line bound.
//
// Why the field was empty and why a test is worth having: replyError derives
// cause_type from the CODE alone, and ERR-ROUTE-UNAVAILABLE covers many different
// refusals at this layer (refusal_cause_map.go:12-17 says so), so the page received
// a refusal it could render only as its code. These two refusals have no host error
// to read — a nil dependency is this composition's state, a decode failure is this
// decoder's own verdict — so the route is the producer and must say which happened.

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stubPalaceGraph struct {
	seen seam.PalaceGraphQuery
	hits int
}

func (s *stubPalaceGraph) QueryGraph(_ context.Context, in seam.PalaceGraphQuery) (seam.PalaceGraphPage, error) {
	s.seen, s.hits = in, s.hits+1
	return seam.PalaceGraphPage{Database: in.Database, Direction: in.Direction,
		Memory: seam.PalaceGraphMemory{ID: in.MemoryID}, Offset: in.Offset, Limit: in.Limit}, nil
}

func palaceGraphDeps(graph seam.PalaceGraphService) Deps {
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
			PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:       NewLanes(DefaultLaneConfig(), nil),
		PalaceGraph: graph,
	}
}

// A NIL service is capability-not-wired: the route exists and this composition has
// no Palace graph behind it. Not dependency-unavailable, which would tell an
// operator a reachable thing went down.
func TestPalaceGraphRouteClassifiesAnUnwiredComposition(t *testing.T) {
	post := sendQuery(t, palaceGraphDeps(nil), SchemaPalaceGraphQuery,
		map[string]any{"database": "prime", "memory_id": 4})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeRouteUnavailable)
	}
	if payload.CauseType != seam.RefusalCapabilityNotWired {
		t.Fatalf("cause_type = %q, want %q", payload.CauseType, seam.RefusalCapabilityNotWired)
	}
}

// Every DECODE refusal this boundary produces is malformed-request, whatever the
// field. The table covers one of each shape the decoder refuses, because the defect
// was a whole path arriving unclassified rather than one branch of it.
func TestPalaceGraphRouteClassifiesEveryDecodeRefusal(t *testing.T) {
	for _, row := range []struct {
		name    string
		payload map[string]any
	}{
		{"absent database", map[string]any{"memory_id": 4}},
		{"padded database", map[string]any{"database": " prime", "memory_id": 4}},
		{"non-positive memory id", map[string]any{"database": "prime", "memory_id": 0}},
		{"unknown direction", map[string]any{"database": "prime", "memory_id": 4, "direction": "sideways"}},
		{"negative offset", map[string]any{"database": "prime", "memory_id": 4, "offset": -1}},
		{"limit past the bound", map[string]any{"database": "prime", "memory_id": 4, "limit": 101}},
		{"unknown field", map[string]any{"database": "prime", "memory_id": 4, "nope": 1}},
	} {
		t.Run(row.name, func(t *testing.T) {
			service := &stubPalaceGraph{}
			post := sendQuery(t, palaceGraphDeps(service), SchemaPalaceGraphQuery, row.payload)
			payload := recallRefusal(t, post)
			if service.hits != 0 {
				t.Errorf("a refused request reached the service %d time(s)", service.hits)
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

// A well-formed query still reaches the service and still answers, so the two
// classifications above are not paid for with a route that refuses everything.
func TestPalaceGraphRouteStillAnswersAWellFormedQuery(t *testing.T) {
	service := &stubPalaceGraph{}
	post := sendQuery(t, palaceGraphDeps(service), SchemaPalaceGraphQuery,
		map[string]any{"database": "prime", "memory_id": 4})
	if service.hits != 1 || service.seen.Database != "prime" || service.seen.MemoryID != 4 ||
		service.seen.Direction != "both" || service.seen.Limit != 25 {
		t.Fatalf("the query did not reach the service with its defaults applied: %#v", service.seen)
	}
	if _, ok := replyInner(t, post).(seam.PalaceGraphPage); !ok {
		t.Fatalf("reply type = %T, want seam.PalaceGraphPage", replyInner(t, post))
	}
}
