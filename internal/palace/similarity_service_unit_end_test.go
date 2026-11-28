package palace

// The similarity reads' other endings: a stale input and a closed projection
// are INFO refusals carrying their typed cause, and a policy reader's own
// error is an ERROR failure that keeps the error's text. A failed read's
// effect stays unknown: a current read may have started a rebuild.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSimilarityReadRefusalsAndFailureEndInOneUnitEvent(t *testing.T) {
	cases := []struct {
		name       string
		policy     SimilarityPolicyReader
		close      bool
		wantOut    seam.UnitOutcome
		wantEffect seam.EffectState
		wantLevel  string
		wantCode   seam.Code
		wantType   string
		wantDetail string
	}{
		{name: "stale", policy: func(context.Context) (SimilarityPolicy, uint64, error) {
			return SimilarityPolicy{}, 0, similarityRebuildStale()
		}, wantOut: seam.UnitOutcomeRefused, wantEffect: seam.EffectNone, wantLevel: "INFO", wantCode: seam.CodeGenerationStale, wantType: CauseProjectionStale},
		{name: "unavailable", close: true, wantOut: seam.UnitOutcomeRefused, wantEffect: seam.EffectNone, wantLevel: "INFO", wantCode: seam.CodeRouteUnavailable, wantType: CauseProjectionUnavailable},
		{name: "failed", policy: func(context.Context) (SimilarityPolicy, uint64, error) {
			return SimilarityPolicy{}, 0, errors.New("policy settings unreadable")
		}, wantOut: seam.UnitOutcomeFailed, wantEffect: seam.EffectUnknown, wantLevel: "ERROR", wantDetail: "policy settings unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, logs := openUnitStore(t)
			a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
			projection := NewSimilarityProjection(store, tc.policy, similarityTestCohortReader(2), slog.Default())
			if tc.close {
				_ = projection.Close()
			}
			service := NewSimilarityService(store, projection)
			if _, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessCurrent}); err == nil {
				t.Fatal("the read was served")
			}
			events := logs.unitEvents(t, "palace.similarity.neighbors")
			if len(events) != 1 {
				t.Fatalf("neighbors events = %d, want exactly 1:\n%v", len(events), events)
			}
			ev := events[0]
			if ev[seam.KeyOutcome] != string(tc.wantOut) || ev[seam.KeyEffectState] != string(tc.wantEffect) || ev["level"] != tc.wantLevel {
				t.Fatalf("read ended %v/%v at %v, want %s/%s at %s\n%v", ev[seam.KeyOutcome], ev[seam.KeyEffectState], ev["level"], tc.wantOut, tc.wantEffect, tc.wantLevel, ev)
			}
			cause := unitGroup(ev, "cause")
			if tc.wantCode != "" && (cause["code"] != string(tc.wantCode) || cause["type"] != tc.wantType) {
				t.Fatalf("cause = %v, want code %s type %s", cause, tc.wantCode, tc.wantType)
			}
			if tc.wantDetail != "" && cause["detail"] != tc.wantDetail {
				t.Fatalf("cause = %v, want the error's own text %q", cause, tc.wantDetail)
			}
		})
	}
}
