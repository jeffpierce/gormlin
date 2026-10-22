package palace

// graph_error_cause_test.go — ruling 65's assertion half: "Tests assert each
// refusal reaches the route with `cause_type` present."
//
// W-native; no quarry provenance. The quarry classified nothing, so there is no
// quarry test to carry.
//
// Two halves, because "reaches the route with cause_type present" is two facts:
//
//   - TestGraphRefusalsCarryACauseTypeFromTheRealStages drives the REAL services
//     (Store.QueryGraph, the crosslink query/follow service, the graph
//     context/expand service) into one refusal per cause token those three
//     stages produce, and asserts the returned seam.TypedError carries both the
//     stage's own token in UnderlyingCause.Type and a registered cause_type in
//     CauseType. These are distinct fields (internal/seam/errors.go:139-147) and
//     the gap ruling 65 closes was that only the first was ever filled.
//   - internal/bridge/route_palace_cause_type_test.go is the route half: it
//     asserts the five bridge routes put that value on the wire reply.
//
// The value-level table is deliberately per refusal rather than per stage: the
// expensive failure this prevents is a NEW call site added with a cause token
// that has no row, which would reach the page unclassified while build, vet and
// every other test stayed green.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// causeTypeOf reads the two fields a refusal must carry. It fails the row rather
// than returning a zero value, because a refusal that is not a seam.TypedError at
// all is the same defect from the page's point of view.
func causeTypeOf(t *testing.T, err error) (seam.RefusalCause, string) {
	t.Helper()
	if err == nil {
		t.Fatal("the stage accepted a request it must refuse")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("refusal is not a seam.TypedError, so no cause_type can reach the route: %v", err)
	}
	return typed.CauseType, typed.UnderlyingCause.Type
}

// assertRefusal is one row: the stage refused, named the token it logs, and
// classified that token into the closed wire vocabulary.
func assertRefusal(t *testing.T, label string, err error, wantCause string, wantType seam.RefusalCause) {
	t.Helper()
	gotType, gotCause := causeTypeOf(t, err)
	if gotCause != wantCause {
		t.Fatalf("%s: underlying_cause.type = %q, want %q", label, gotCause, wantCause)
	}
	if gotType == seam.RefusalUnclassified {
		t.Fatalf("%s: cause_type is absent; ruling 65 requires the producing stage to fill it (cause %q)", label, gotCause)
	}
	if gotType != wantType {
		t.Fatalf("%s: cause_type = %q, want %q", label, gotType, wantType)
	}
	if !gotType.Valid() {
		t.Fatalf("%s: cause_type %q is not in seam's closed vocabulary", label, gotType)
	}
}

func TestGraphRefusalsCarryACauseTypeFromTheRealStages(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	crosslinks := NewCrosslinkService(store, store, slog.Default())
	graph := NewGraphContextService(store, slog.Default())
	zero, negative := 0, -1

	t.Run("graph query", func(t *testing.T) {
		var absent *Store
		_, err := absent.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "prime", MemoryID: 1})
		assertRefusal(t, "nil store", err, "store_unavailable", seam.RefusalCapabilityNotWired)

		_, err = store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "", MemoryID: 1})
		assertRefusal(t, "blank database", err, "invalid_query", seam.RefusalMalformedRequest)

		_, err = store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "prime", MemoryID: 1, Direction: "sideways"})
		assertRefusal(t, "unknown direction", err, "invalid_direction", seam.RefusalMalformedRequest)

		_, err = store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "prime", MemoryID: 1, Limit: 101})
		assertRefusal(t, "limit past the bound", err, "query_limit_bound", seam.RefusalRequestTooLarge)

		_, err = store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "uncatalogued", MemoryID: 1})
		assertRefusal(t, "uncatalogued database", err, "snapshot_unavailable", seam.RefusalTargetNotFound)

		_, err = store.QueryGraph(ctx, seam.PalaceGraphQuery{Database: "prime", MemoryID: 999999})
		assertRefusal(t, "absent memory", err, "memory_missing", seam.RefusalTargetNotFound)
	})

	t.Run("crosslink query", func(t *testing.T) {
		_, err := crosslinks.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "", MemoryID: 1})
		assertRefusal(t, "blank database", err, "crosslink_query_invalid", seam.RefusalMalformedRequest)

		_, err = crosslinks.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Offset: -1})
		assertRefusal(t, "negative offset", err, "crosslink_page_invalid", seam.RefusalMalformedRequest)

		_, err = crosslinks.QueryCrosslinks(ctx, seam.PalaceCrosslinkQuery{Database: "prime", MemoryID: 1, Limit: 1000})
		assertRefusal(t, "limit past the bound", err, "crosslink_limit_bound", seam.RefusalRequestTooLarge)
	})

	t.Run("crosslink follow", func(t *testing.T) {
		_, err := crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 0,
			Databases: []string{"prime"}})
		assertRefusal(t, "non-positive memory id", err, "crosslink_query_invalid", seam.RefusalMalformedRequest)

		_, err = crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1})
		assertRefusal(t, "empty scope", err, "crosslink_scope_empty", seam.RefusalMissingCoordinates)

		wide := make([]string, 0, ProjectionMaxViewSetDatabases+1)
		for i := 0; i <= ProjectionMaxViewSetDatabases; i++ {
			wide = append(wide, string(rune('a'+i)))
		}
		_, err = crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: wide})
		assertRefusal(t, "scope past the bound", err, "crosslink_scope_bound_exceeded", seam.RefusalRequestTooLarge)

		_, err = crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"prime", ""}})
		assertRefusal(t, "malformed scope name", err, "crosslink_scope_invalid", seam.RefusalMalformedRequest)

		_, err = crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"prime", "prime"}})
		assertRefusal(t, "duplicate scope name", err, "crosslink_scope_duplicate", seam.RefusalMalformedRequest)

		_, err = crosslinks.FollowCrosslinks(ctx, seam.PalaceCrosslinkFollow{Database: "prime", MemoryID: 1,
			Databases: []string{"vault"}})
		assertRefusal(t, "scope omits the queried database", err,
			"crosslink_scope_missing_database", seam.RefusalMissingCoordinates)
	})

	t.Run("graph context", func(t *testing.T) {
		_, err := graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "", SeedIDs: []int64{1}})
		assertRefusal(t, "blank database", err, "graph_database_invalid", seam.RefusalMalformedRequest)

		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime"})
		assertRefusal(t, "no seeds", err, "graph_seeds_empty", seam.RefusalMissingCoordinates)

		many := make([]int64, graphContextMaxSeeds+1)
		for i := range many {
			many[i] = int64(i + 1)
		}
		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime", SeedIDs: many})
		assertRefusal(t, "seeds past the bound", err, "graph_seeds_bound_exceeded", seam.RefusalRequestTooLarge)

		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime", SeedIDs: []int64{0}})
		assertRefusal(t, "non-positive seed", err, "graph_seed_invalid", seam.RefusalMalformedRequest)

		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime", SeedIDs: []int64{1, 1}})
		assertRefusal(t, "duplicate seed", err, "graph_seed_duplicate", seam.RefusalMalformedRequest)

		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime", SeedIDs: []int64{1}, Depth: 3})
		assertRefusal(t, "depth out of range", err, "graph_context_depth_invalid", seam.RefusalMalformedRequest)

		_, err = graph.GraphContext(ctx, seam.PalaceGraphContextQuery{Database: "prime", SeedIDs: []int64{1}, Mode: "raw"})
		assertRefusal(t, "unknown mode", err, "graph_context_mode_invalid", seam.RefusalMalformedRequest)
	})

	t.Run("graph expand", func(t *testing.T) {
		_, err := graph.ExpandGraph(ctx, seam.PalaceGraphExpandQuery{Database: "", SeedIDs: []int64{1},
			FanoutCap: &zero, VisitedNodeCap: &zero})
		assertRefusal(t, "blank database", err, "graph_database_invalid", seam.RefusalMalformedRequest)

		_, err = graph.ExpandGraph(ctx, seam.PalaceGraphExpandQuery{Database: "prime", SeedIDs: []int64{1}})
		assertRefusal(t, "absent caps", err, "graph_expand_cap_required", seam.RefusalMissingCoordinates)

		_, err = graph.ExpandGraph(ctx, seam.PalaceGraphExpandQuery{Database: "prime", SeedIDs: []int64{1},
			FanoutCap: &negative, VisitedNodeCap: &zero})
		assertRefusal(t, "negative cap", err, "graph_expand_cap_negative", seam.RefusalMalformedRequest)
	})
}

// TestGraphRefusalCauseTableIsTotalOverTheCodePhasePairs covers the second layer:
// a cause token the exact table does not name (graph_mutation.go:39 passes a
// validation error's own text) must still reach the route classified. Every
// (code, phase) pair graphError is constructed with therefore needs a row.
func TestGraphRefusalCauseTableIsTotalOverTheCodePhasePairs(t *testing.T) {
	pairs := []graphRefusalCodePhase{
		{seam.CodeProtocolUnqualified, seam.PhaseValidation},
		{seam.CodeRouteUnavailable, seam.PhaseRouting},
		{seam.CodeRouteUnavailable, seam.PhaseReconciliation},
		{seam.CodeGenerationStale, seam.PhaseValidation},
		{seam.CodeCommitConflict, seam.PhaseReconciliation},
		{seam.CodeCommitConflict, seam.PhaseCommit},
	}
	for _, pair := range pairs {
		cause := graphRefusalCause(pair.code, pair.phase, "an unmapped free-text cause")
		if cause == seam.RefusalUnclassified {
			t.Fatalf("code %q phase %q has no fallback row, so a refusal with a free-text cause reaches the route unclassified",
				pair.code, pair.phase)
		}
		if !cause.Valid() {
			t.Fatalf("code %q phase %q maps to %q, which is not in seam's closed vocabulary", pair.code, pair.phase, cause)
		}
	}
}

// Every exact row must also be a registered value: an unregistered one would be
// dropped at the wire boundary, leaving the field absent on a refusal the stage
// understood exactly.
func TestGraphRefusalByCauseIsEntirelyInTheClosedVocabulary(t *testing.T) {
	if len(graphRefusalByCause) == 0 {
		t.Fatal("the exact-cause table is empty")
	}
	for cause, refusal := range graphRefusalByCause {
		if !refusal.Valid() || refusal == seam.RefusalUnclassified {
			t.Fatalf("cause %q maps to %q, which wire-contract.v1.md does not list", cause, refusal)
		}
	}
}
