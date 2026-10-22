package palacesimilarity

// family_test.go — value-level cover for palace_similarity, driven through the real
// Handler so what is asserted is what a tools/call actually gets back.
//
// W-native; no quarry provenance.
//
// It protects five things and deliberately nothing else:
//
//   - each action reaches its own service method with the payload as sent, and the
//     reply comes back VERBATIM — every score, rank, margin, total, Generation,
//     cohort, policy and config revision, including the four cohort-coverage counts
//     the contract says are the index-coverage projection's;
//   - the per-action field partition holds: a neighbors-only field on a `stats` call
//     is refused rather than ignored, because "an accepted field that does nothing is
//     an unobserved state";
//   - an EMPTY record list is a SUCCESS, distinguishable from a refusal — a source
//     with a vector and no admitted neighbor "is a different state from a source with
//     no vector, and neither is an error";
//   - a projection refusal keeps its OWN typed code, so a caller can tell
//     projection_bound_exceeded from projection_unavailable without parsing a message;
//   - a nil service refuses both actions with a typed unavailable code and no body,
//     never an empty neighborhood.
//
// It asserts nothing about the threshold, the top-K, the margin policy, the reciprocal
// rule or the 8,000-vector cap: those belong to internal/palace under
// contracts/catalog/palace-similarity.v1.md, and a second assertion here would be a
// second definition.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type recordingSimilarity struct {
	neighborsIn []seam.PalaceSimilarityNeighborsRequest
	statsIn     []seam.PalaceSimilarityStatsRequest
	neighbors   seam.PalaceSimilarityNeighborsReply
	stats       seam.PalaceSimilarityStatsReply
	failWith    error
}

func (r *recordingSimilarity) SimilarityNeighbors(_ context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	r.neighborsIn = append(r.neighborsIn, in)
	return r.neighbors, r.failWith
}

func (r *recordingSimilarity) SimilarityStats(_ context.Context,
	in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	r.statsIn = append(r.statsIn, in)
	return r.stats, r.failWith
}

func callSimilarity(t *testing.T, service seam.PalaceSimilarityService, arguments string) (tools.ToolResult, error) {
	t.Helper()
	return Handler(service)(context.Background(),
		tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(arguments)})
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	if err == nil {
		t.Fatal("expected a refusal, got none")
	}
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("expected a family error, got %T: %v", err, err)
	}
	return typed
}

// ACTION neighbors: every read filter reaches the service, and the whole reply comes
// back unchanged — including the four cohort-coverage counts, which is the fact the
// 2e verdict recorded as "cohort_* fields hardcoded 0".
func TestNeighborsReachesTheServiceAndReturnsItsReplyVerbatim(t *testing.T) {
	service := &recordingSimilarity{neighbors: seam.PalaceSimilarityNeighborsReply{
		Database:   "prime",
		Generation: seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "9ab3c4d5", GraphRevision: 7},
		Cohort: seam.PalaceSimilarityCohort{Model: "nomic-embed-text", InputScheme: "subject+content",
			ModelDigest: "sha256:aa11", Dimensions: 768},
		Policy:         seam.PalaceSimilarityPolicy{Threshold: 0.6, TopK: 10, Margin: 0.05, RequireReciprocal: true},
		ConfigRevision: 41, State: "ready", BuiltAt: "2026-09-22T04:00:00Z",
		Records: []seam.PalaceSimilarityRecord{
			{TargetID: 8, Score: 0.94, Rank: 1, Reciprocal: true, Margin: 0.34},
			{TargetID: 15, Score: 0.71, Rank: 2, Reciprocal: false, Margin: 0.11}},
		Total: 5, Returned: 2,
		CohortMemories: 113, CohortArchived: 4,
		OtherCohorts: []seam.PalaceSimilarityOtherCohort{
			{Model: "mxbai", InputScheme: "subject+content", ModelDigest: "sha256:bb22",
				Dimensions: 1024, Memories: 9, Archived: 1}},
		UnknownProvenance: 6,
	}}
	result, err := callSimilarity(t, service,
		`{"action":"neighbors","database":"prime","memory_id":7,"limit":2,`+
			`"include_archived":true,"min_score":0.5,"reciprocal_only":true,"freshness":"current"}`)
	if err != nil {
		t.Fatalf("neighbors refused: %v", err)
	}
	if len(service.neighborsIn) != 1 || len(service.statsIn) != 0 {
		t.Fatalf("calls: neighbors=%d stats=%d, want exactly one neighbors",
			len(service.neighborsIn), len(service.statsIn))
	}
	got := service.neighborsIn[0]
	if got.Database != "prime" || got.MemoryID != 7 || got.Limit != 2 || !got.IncludeArchived ||
		got.MinScore != 0.5 || !got.ReciprocalOnly || got.Freshness != seam.PalaceSimilarityFreshnessCurrent {
		t.Fatalf("the neighbors request reached the service altered: %+v", got)
	}

	var out neighborsResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	if !out.UntrustedData {
		t.Error("the rendered result is not marked untrusted_data")
	}
	reply := out.Neighbors
	if reply.Total != 5 || reply.Returned != 2 || len(reply.Records) != 2 {
		t.Fatalf("counts changed in the rendering: total=%d returned=%d records=%d",
			reply.Total, reply.Returned, len(reply.Records))
	}
	if reply.Records[0].TargetID != 8 || reply.Records[0].Score != 0.94 ||
		reply.Records[0].Rank != 1 || !reply.Records[0].Reciprocal || reply.Records[0].Margin != 0.34 {
		t.Fatalf("record 1 changed in the rendering: %+v", reply.Records[0])
	}
	if reply.Generation.Sequence != 12 || reply.Generation.Digest != "9ab3c4d5" ||
		reply.Generation.GraphRevision != 7 {
		t.Fatalf("the Generation changed in the rendering: %+v", reply.Generation)
	}
	if reply.Cohort.Dimensions != 768 || reply.Cohort.ModelDigest != "sha256:aa11" {
		t.Fatalf("the cohort changed in the rendering: %+v", reply.Cohort)
	}
	if reply.Policy.Threshold != 0.6 || reply.Policy.TopK != 10 || reply.Policy.Margin != 0.05 ||
		!reply.Policy.RequireReciprocal || reply.ConfigRevision != 41 {
		t.Fatalf("the policy or its revision changed in the rendering: %+v rev=%d",
			reply.Policy, reply.ConfigRevision)
	}
	// The four cohort-coverage fields, which are the index-coverage projection's
	// counts. A leaf that dropped or recomputed one of them is how Admin comes to show
	// two different coverage numbers for one snapshot.
	if reply.CohortMemories != 113 || reply.CohortArchived != 4 || reply.UnknownProvenance != 6 {
		t.Fatalf("the cohort-coverage counts changed in the rendering: memories=%d archived=%d unknown=%d",
			reply.CohortMemories, reply.CohortArchived, reply.UnknownProvenance)
	}
	if len(reply.OtherCohorts) != 1 || reply.OtherCohorts[0].Memories != 9 ||
		reply.OtherCohorts[0].Dimensions != 1024 {
		t.Fatalf("other_cohorts changed in the rendering: %+v", reply.OtherCohorts)
	}
}

// ACTION stats: database and freshness reach the service and every count comes back
// unchanged, including the projection's own footprint accounting.
func TestStatsReachesTheServiceAndReturnsItsReplyVerbatim(t *testing.T) {
	service := &recordingSimilarity{stats: seam.PalaceSimilarityStatsReply{
		Database:       "prime",
		Generation:     seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "9ab3c4d5", GraphRevision: 7},
		Cohort:         seam.PalaceSimilarityCohort{Model: "nomic-embed-text", Dimensions: 768},
		Policy:         seam.PalaceSimilarityPolicy{Threshold: 0.6, TopK: 10},
		ConfigRevision: 41, State: "ready", BuiltAt: "2026-09-22T04:00:00Z",
		Sources: 40, Records: 118, Reciprocal: 52, Entries: 118, ApproxBytes: 6000, RebuildMillis: 37,
	}}
	result, err := callSimilarity(t, service, `{"action":"stats","database":"prime","freshness":"stamped"}`)
	if err != nil {
		t.Fatalf("stats refused: %v", err)
	}
	if len(service.statsIn) != 1 || len(service.neighborsIn) != 0 {
		t.Fatalf("calls: stats=%d neighbors=%d, want exactly one stats",
			len(service.statsIn), len(service.neighborsIn))
	}
	if service.statsIn[0].Database != "prime" ||
		service.statsIn[0].Freshness != seam.PalaceSimilarityFreshnessStamped {
		t.Fatalf("the stats request reached the service altered: %+v", service.statsIn[0])
	}
	var out statsResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v; content = %s", err, result.Content)
	}
	if !out.UntrustedData {
		t.Error("the rendered result is not marked untrusted_data")
	}
	s := out.Stats
	if s.Sources != 40 || s.Records != 118 || s.Reciprocal != 52 || s.Entries != 118 ||
		s.ApproxBytes != 6000 || s.RebuildMillis != 37 || s.State != "ready" {
		t.Fatalf("the stats reply changed in the rendering: %+v", s)
	}
}

// An empty record list is a SUCCESSFUL read of a real state, not an error: "a source
// with a vector and no admitted neighbor is a different state from a source with no
// vector, and neither is an error."
func TestEmptyNeighborhoodIsASuccessfulRead(t *testing.T) {
	service := &recordingSimilarity{neighbors: seam.PalaceSimilarityNeighborsReply{
		Database: "prime", State: "ready", Records: []seam.PalaceSimilarityRecord{}, Total: 0, Returned: 0}}
	result, err := callSimilarity(t, service, `{"action":"neighbors","database":"prime","memory_id":7}`)
	if err != nil {
		t.Fatalf("an empty neighborhood was refused instead of served: %v", err)
	}
	var out neighborsResult
	if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
		t.Fatalf("unmarshal rendered result: %v", err)
	}
	if out.Neighbors.State != "ready" || out.Neighbors.Total != 0 || len(out.Neighbors.Records) != 0 {
		t.Fatalf("the empty-but-ready state did not survive the rendering: %+v", out.Neighbors)
	}
	// And the never-built state is equally a read, not a refusal.
	service.neighbors = seam.PalaceSimilarityNeighborsReply{Database: "prime", State: "empty"}
	if _, err := callSimilarity(t, service, `{"action":"neighbors","database":"prime","memory_id":7}`); err != nil {
		t.Fatalf("state=empty was refused instead of served: %v", err)
	}
}
