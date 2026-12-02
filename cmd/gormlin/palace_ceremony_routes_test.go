package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

func TestSimilarityToolRouteKeepsNeighborsWhenCoverageStampMoves(t *testing.T) {
	var logs strings.Builder
	inner := &stubSimilarityService{reply: seam.PalaceSimilarityNeighborsReply{
		Database: "main", State: "ready", Generation: seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "d12"},
		Records: []seam.PalaceSimilarityRecord{{TargetID: 8, Score: 0.91, Rank: 1}}, Total: 1, Returned: 1,
		CoverageStamp: &seam.PalaceSimilarityCoverageStamp{Generation: seam.PalaceIndexCoverageGeneration{Sequence: 11, Digest: "d11"}, State: "ready"},
	}}
	reader := &similarityCoverageReader{inner: inner, log: slog.New(slog.NewTextHandler(&logs, nil))}
	result, err := palacesimilarity.Handler(reader)(context.Background(), tools.ToolCall{Name: palacesimilarity.FamilyName,
		Arguments: []byte(`{"action":"neighbors","database":"main","memory_id":1}`)})
	if err != nil || result.IsError {
		t.Fatalf("similarity route refused a changed stamp: result=%+v err=%v", result, err)
	}
	if len(inner.in) != 2 || inner.in[1].Freshness != seam.PalaceSimilarityFreshnessCurrent {
		t.Fatalf("route did not refresh once: requests=%+v", inner.in)
	}
	var rendered struct {
		Neighbors seam.PalaceSimilarityNeighborsReply `json:"neighbors"`
	}
	if err := json.Unmarshal([]byte(result.Content), &rendered); err != nil {
		t.Fatalf("decode similarity result: %v; %s", err, result.Content)
	}
	if rendered.Neighbors.Generation.Sequence != 12 || rendered.Neighbors.CoverageStamp != nil ||
		len(rendered.Neighbors.Records) != 1 ||
		rendered.Neighbors.Records[0].TargetID != 8 {
		t.Fatalf("route hid its neighbors or kept a coverage_stamp from another generation: %+v", rendered.Neighbors)
	}
	if rendered.Neighbors.CoverageUnavailable == nil || rendered.Neighbors.CoverageUnavailable.Note != "coverage counts unavailable" ||
		rendered.Neighbors.CoverageUnavailable.Cause != "coverage_stamp_mismatch" || rendered.Neighbors.CohortMemories != nil ||
		rendered.Neighbors.CohortArchived != nil || rendered.Neighbors.OtherCohorts != nil || rendered.Neighbors.UnrecordedProvenance != nil {
		t.Fatalf("coverage counts were not omitted with an explanation: %+v", rendered.Neighbors)
	}
	var wire struct {
		Neighbors map[string]json.RawMessage `json:"neighbors"`
	}
	if err := json.Unmarshal([]byte(result.Content), &wire); err != nil {
		t.Fatalf("decode raw similarity result: %v; %s", err, result.Content)
	}
	for _, field := range []string{"cohort_memories", "cohort_archived", "other_cohorts", "unrecorded_provenance"} {
		if _, ok := wire.Neighbors[field]; ok {
			t.Errorf("unavailable coverage field %q was present: %s", field, result.Content)
		}
	}
	if !strings.Contains(logs.String(), `msg="palace similarity coverage reread"`) ||
		!strings.Contains(logs.String(), "cause=coverage_stamp_mismatch") || !strings.Contains(logs.String(), "receipt=true") ||
		!strings.Contains(logs.String(), "coverage counts not returned") || !strings.Contains(logs.String(), "coverage_generation=11") || !strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("coverage mismatch WARN receipt missing: %s", logs.String())
	}
}
