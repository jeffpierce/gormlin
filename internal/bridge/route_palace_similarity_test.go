package bridge

// W-native. Targeted regression support for one concrete shared wire contract:
// gormlin.palace.similarity.neighbors.v1 and .stats.v1 must REACH
// seam.PalaceSimilarityService with the request the Admin › Memory Bank control sent,
// must carry the reply back unchanged, and must refuse rather than answer an empty
// neighborhood when no service is wired.
//
// It exists because the routes and the service are wired together by a THIRD file
// (cmd/gormlin/palace_similarity.go feeding bridge.Deps.PalaceSimilarity), and a nil
// dependency there is invisible from a passing build and from every internal/palace
// test: the page would simply be told "Memory Bank similarity is unavailable" forever.
// That is exactly the state the 2e verify run found and wrote as "zero callers of
// NewSimilarityService/NewSimilarityProjection outside internal/palace". The full
// witness is still a neighbors read from Admin › Memory Bank with its rebuild log line.
//
// It also pins the two rules this boundary owns and nothing else: both verbs are
// QUERIES and never commands, and a nil service refuses capability-not-wired.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordingSimilarity answers both verbs and keeps exactly what the route decoded, so
// the assertion is about the wire and not about the projection.
type recordingSimilarity struct {
	neighbors seam.PalaceSimilarityNeighborsRequest
	stats     seam.PalaceSimilarityStatsRequest
	calls     int
	failWith  error
}

func (r *recordingSimilarity) SimilarityNeighbors(_ context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	r.calls++
	r.neighbors = in
	if r.failWith != nil {
		return seam.PalaceSimilarityNeighborsReply{}, r.failWith
	}
	return seam.PalaceSimilarityNeighborsReply{
		Database:       in.Database,
		Generation:     seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "9ab3c4d5", GraphRevision: 7},
		Cohort:         seam.PalaceSimilarityCohort{Model: "nomic-embed-text", Dimensions: 768},
		Policy:         seam.PalaceSimilarityPolicy{Threshold: 0.6, TopK: 10},
		ConfigRevision: 41, State: "ready",
		Records: []seam.PalaceSimilarityRecord{{TargetID: 8, Score: 0.94, Rank: 1, Reciprocal: true}},
		Total:   3, Returned: 1, CohortMemories: 113, CohortArchived: 4, UnknownProvenance: 6,
	}, nil
}

func (r *recordingSimilarity) SimilarityStats(_ context.Context,
	in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	r.calls++
	r.stats = in
	if r.failWith != nil {
		return seam.PalaceSimilarityStatsReply{}, r.failWith
	}
	return seam.PalaceSimilarityStatsReply{Database: in.Database, State: "ready",
		Sources: 40, Records: 118, Reciprocal: 52, Entries: 118, ApproxBytes: 6000, RebuildMillis: 37}, nil
}

func similarityDeps(t *testing.T, service seam.PalaceSimilarityService) Deps {
	t.Helper()
	return Deps{
		Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1,
			PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:            NewLanes(DefaultLaneConfig(), nil),
		PalaceSimilarity: service,
	}
}

func sendSimilarity(t *testing.T, deps Deps, kind Kind, schema string, payload map[string]any) postedMessage {
	t.Helper()
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{
		"schema_version": schema,
		"correlation_id": "corr-similarity",
		"payload":        payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(kind), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply posted for the Palace similarity request")
	return postedMessage{}
}

func TestPalaceSimilarityNeighborsReachesTheServiceWithEveryFilter(t *testing.T) {
	service := &recordingSimilarity{}
	post := sendSimilarity(t, similarityDeps(t, service), KindQuery, SchemaPalaceSimilarityNeighbors,
		map[string]any{"database": "prime", "memory_id": 7, "limit": 5,
			"include_archived": true, "min_score": 0.5, "reciprocal_only": true, "freshness": "current"})

	if service.calls != 1 {
		t.Fatalf("service calls = %d, want exactly one; the route did not reach the service", service.calls)
	}
	got := service.neighbors
	if got.Database != "prime" || got.MemoryID != 7 || got.Limit != 5 || !got.IncludeArchived ||
		got.MinScore != 0.5 || !got.ReciprocalOnly || got.Freshness != seam.PalaceSimilarityFreshnessCurrent {
		t.Fatalf("the request reached the service altered: %+v", got)
	}

	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T (a refusal, not the projection's reply)", post.payload)
	}
	if outer.SchemaVersion != SchemaPalaceSimilarityNeighbors {
		t.Fatalf("reply schema = %q, want %q", outer.SchemaVersion, SchemaPalaceSimilarityNeighbors)
	}
	reply, ok := outer.Inner.(seam.PalaceSimilarityNeighborsReply)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceSimilarityNeighborsReply", outer.Inner)
	}
	// Carried verbatim, including the four cohort-coverage counts and the provenance
	// stamp: a boundary that recomputed one of them is how two surfaces come to
	// disagree about one snapshot.
	if reply.Total != 3 || reply.Returned != 1 || len(reply.Records) != 1 ||
		reply.Records[0].TargetID != 8 || reply.Records[0].Score != 0.94 {
		t.Fatalf("the reply changed at the boundary: %+v", reply)
	}
	if reply.Generation.Sequence != 12 || reply.Generation.Digest != "9ab3c4d5" ||
		reply.ConfigRevision != 41 || reply.State != "ready" {
		t.Fatalf("the provenance stamp changed at the boundary: %+v", reply)
	}
	if reply.CohortMemories != 113 || reply.CohortArchived != 4 || reply.UnknownProvenance != 6 {
		t.Fatalf("the cohort-coverage counts changed at the boundary: %+v", reply)
	}
}

func TestPalaceSimilarityStatsReachesTheServiceAndCarriesItsCounts(t *testing.T) {
	service := &recordingSimilarity{}
	post := sendSimilarity(t, similarityDeps(t, service), KindQuery, SchemaPalaceSimilarityStats,
		map[string]any{"database": "prime", "freshness": "stamped"})

	if service.calls != 1 || service.stats.Database != "prime" ||
		service.stats.Freshness != seam.PalaceSimilarityFreshnessStamped {
		t.Fatalf("the stats request did not reach the service intact: calls=%d %+v",
			service.calls, service.stats)
	}
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("unexpected payload type %T", post.payload)
	}
	reply, ok := outer.Inner.(seam.PalaceSimilarityStatsReply)
	if !ok {
		t.Fatalf("reply payload type = %T, want seam.PalaceSimilarityStatsReply", outer.Inner)
	}
	if reply.Sources != 40 || reply.Records != 118 || reply.Reciprocal != 52 ||
		reply.Entries != 118 || reply.ApproxBytes != 6000 || reply.RebuildMillis != 37 {
		t.Fatalf("the stats reply changed at the boundary: %+v", reply)
	}
}

// A nil service refuses with capability-not-wired and never an empty neighborhood:
// "no caller may conclude 'no similar memories' from a snapshot that failed to load",
// and an unwired host is the same mistake one level further out.
func TestPalaceSimilarityRefusesWhenUnwired(t *testing.T) {
	for _, schema := range []string{SchemaPalaceSimilarityNeighbors, SchemaPalaceSimilarityStats} {
		post := sendSimilarity(t, similarityDeps(t, nil), KindQuery, schema,
			map[string]any{"database": "prime", "memory_id": 7})
		payload := recallRefusal(t, post)
		if payload.Code != seam.CodeRouteUnavailable {
			t.Errorf("%s: code = %q, want %q", schema, payload.Code, seam.CodeRouteUnavailable)
		}
		if payload.CauseType != seam.RefusalCapabilityNotWired {
			t.Errorf("%s: cause_type = %q, want %q", schema, payload.CauseType, seam.RefusalCapabilityNotWired)
		}
	}
}

// A malformed payload is THIS boundary's refusal, classified malformed-request, and it
// never reaches the projection.
func TestPalaceSimilarityRefusesMalformedPayloadBeforeTheService(t *testing.T) {
	service := &recordingSimilarity{}
	post := sendSimilarity(t, similarityDeps(t, service), KindQuery, SchemaPalaceSimilarityNeighbors,
		map[string]any{"database": "prime", "memory_id": 7, "nope": true})
	if service.calls != 0 {
		t.Fatalf("a malformed request reached the service %d time(s)", service.calls)
	}
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("code = %q, want %q", payload.Code, seam.CodeProtocolUnqualified)
	}
	if payload.CauseType != seam.RefusalMalformedRequest {
		t.Fatalf("cause_type = %q, want %q", payload.CauseType, seam.RefusalMalformedRequest)
	}
}

// A projection refusal keeps ITS code and ITS classification: the boundary composes
// neither. This is the ruling-65 rule read from the consumer side.
func TestPalaceSimilarityCarriesTheProjectionsOwnCauseType(t *testing.T) {
	service := &recordingSimilarity{failWith: seam.TypedError{
		Code:    seam.CodeRouteUnavailable,
		Message: "The Palace similarity cohort exceeds its 8,000-vector rebuild bound.",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity",
			Type: "projection_bound_exceeded"},
		CauseType: seam.RefusalRequestTooLarge,
	}}
	post := sendSimilarity(t, similarityDeps(t, service), KindQuery, SchemaPalaceSimilarityNeighbors,
		map[string]any{"database": "prime", "memory_id": 7})
	payload := recallRefusal(t, post)
	if payload.Code != seam.CodeRouteUnavailable {
		t.Fatalf("code = %q, want the projection's own %q", payload.Code, seam.CodeRouteUnavailable)
	}
	if payload.CauseType != seam.RefusalRequestTooLarge {
		t.Fatalf("cause_type = %q, want the projection's own %q",
			payload.CauseType, seam.RefusalRequestTooLarge)
	}
}

// Both verbs are QUERIES. A command-kind envelope carrying either is refused by the
// allowlist before any route sees it, because the projection "writes nothing".
func TestPalaceSimilarityVerbsAreQueriesAndNotCommands(t *testing.T) {
	for _, schema := range []string{SchemaPalaceSimilarityNeighbors, SchemaPalaceSimilarityStats} {
		if _, registered := schemaTable[KindCommand][schema]; registered {
			t.Errorf("%s is registered as a command; similarity is query-only", schema)
		}
		if _, registered := schemaTable[KindQuery][schema]; !registered {
			t.Errorf("%s is not registered as a query", schema)
		}
		service := &recordingSimilarity{}
		post := sendSimilarity(t, similarityDeps(t, service), KindCommand, schema,
			map[string]any{"database": "prime", "memory_id": 7})
		if service.calls != 0 {
			t.Errorf("%s: a command-shaped read reached the service", schema)
		}
		if _, ok := post.payload.(errorPayload); !ok {
			t.Errorf("%s: a command-shaped read was answered rather than refused: %T", schema, post.payload)
		}
	}
}
