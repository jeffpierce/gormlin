package bridge

// route_palace_cause_type_test.go — the route half of ruling 65: "Tests assert
// each refusal reaches the route with `cause_type` present."
//
// W-native; no quarry provenance. The quarry had no bridge and no typed refusal.
//
// The producer half lives in internal/palace/graph_error_cause_test.go, which
// asserts the REAL stages fill seam.TypedError.CauseType. This file closes the
// loop the 2e verdict named open (docs/claude-code-palace-2e-result-2026-09-22.md
// "Rulings the prime must make now", item 1): the five Palace read routes that
// carry those refusals must put the value on the wire, not just hold it.
//
// Every row here drives a REAL internal/palace service — not a fake carrying a
// hand-written CauseType — because the defect the 2e refuters found was exactly
// that the stage produced no classification. A fake with the field pre-filled
// would assert the bridge's plumbing and nothing about the producer, and the two
// halves would stay able to drift apart while both tests passed.
//
// internal/bridge does not import internal/palace in production code, and it must
// not: the routes hold seam interfaces. This TEST does, which is safe because
// internal/palace imports only internal/seam — there is no cycle — and it is what
// makes a row's evidence the product's own behaviour rather than a restatement of
// the table.

import (
	"encoding/json"
	"log/slog"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// realPalaceCauseDeps wires the three real read services over one temporary
// store. The store is empty apart from its default database, which is all these
// rows need: every refusal below is refused at validation, before any snapshot
// is read.
func realPalaceCauseDeps(t *testing.T) Deps {
	t.Helper()
	store, err := palacestore.Open(t.Context(), t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return Deps{
		Endpoint:           &seam.SurfaceEndpoint{EndpointID: "endpoint-1", Generation: 1, PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:              NewLanes(DefaultLaneConfig(), nil),
		Palace:             store,
		PalaceGraph:        store,
		PalaceCrosslink:    palacestore.NewCrosslinkService(store, store, slog.Default()),
		PalaceGraphContext: palacestore.NewGraphContextService(store, slog.Default()),
	}
}

// refusalCauseOnTheWire reads cause_type out of the reply the page actually
// received. It goes through the JSON the route posted rather than the in-package
// errorPayload.Error field, because the page reads the marshalled body and a
// field held only in Go is not a field that reached the route's consumer.
func refusalCauseOnTheWire(t *testing.T, post postedMessage) (seam.RefusalCause, seam.Code) {
	t.Helper()
	raw, err := json.Marshal(post.payload)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		SchemaVersion string `json:"schema_version"`
		Payload       struct {
			Code      seam.Code         `json:"code"`
			CauseType seam.RefusalCause `json:"cause_type"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.SchemaVersion != SchemaBridgeError {
		t.Fatalf("expected a %s refusal, got schema %q: %s", SchemaBridgeError, reply.SchemaVersion, raw)
	}
	return reply.Payload.CauseType, reply.Payload.Code
}

func TestPalaceReadRoutesCarryTheStagesCauseTypeToThePage(t *testing.T) {
	rows := []struct {
		name    string
		schema  string
		payload map[string]any
		want    seam.RefusalCause
	}{
		{
			// graph_query.go: snapshot_unavailable -> target-not-found. This row must
			// name a database that PASSES decodePalaceGraph's shape check and fails in
			// the stage: unlike the crosslink routes, routePalaceGraph validates the
			// request itself (route_palace_graph.go:23-56) and a blank name never
			// reaches the producer at all. That boundary refusal still posts through
			// replyError and carries NO cause_type (route_palace_graph.go:69), which is
			// the graph-query route owner's gap, not ruling 65's — recorded rather
			// than pinned here, because a test asserting today's absence would freeze
			// it.
			name: "graph query refuses an uncatalogued database", schema: SchemaPalaceGraphQuery,
			payload: map[string]any{"database": "uncatalogued", "memory_id": 1},
			want:    seam.RefusalTargetNotFound,
		},
		{
			// graph_query.go: memory_missing -> target-not-found. The code is
			// ERR-GENERATION-STALE, whose code-table row would say generation-stale, so
			// this row also proves replyTypedError PREFERS the producer's value.
			name: "graph query refuses an absent memory", schema: SchemaPalaceGraphQuery,
			payload: map[string]any{"database": "prime", "memory_id": 999999},
			want:    seam.RefusalTargetNotFound,
		},
		{
			name: "crosslink query refuses a limit past the bound", schema: SchemaPalaceCrosslinkQuery,
			payload: map[string]any{"database": "prime", "memory_id": 1, "limit": 1000},
			want:    seam.RefusalRequestTooLarge,
		},
		{
			name: "crosslink follow refuses an empty scope", schema: SchemaPalaceCrosslinkFollow,
			payload: map[string]any{"database": "prime", "memory_id": 1, "databases": []string{}},
			want:    seam.RefusalMissingCoordinates,
		},
		{
			name: "graph context refuses an out-of-range depth", schema: SchemaPalaceGraphContext,
			payload: map[string]any{"database": "prime", "seed_ids": []int64{1}, "depth": 3},
			want:    seam.RefusalMalformedRequest,
		},
		{
			name: "graph expand refuses absent caps", schema: SchemaPalaceGraphExpand,
			payload: map[string]any{"database": "prime", "seed_ids": []int64{1}},
			want:    seam.RefusalMissingCoordinates,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			post := sendQuery(t, realPalaceCauseDeps(t), row.schema, row.payload)
			cause, code := refusalCauseOnTheWire(t, post)
			if cause == seam.RefusalUnclassified {
				t.Fatalf("%s refused with code %q and NO cause_type: the page has to parse the message to know what happened (ruling 65)",
					row.schema, code)
			}
			if cause != row.want {
				t.Fatalf("%s cause_type = %q, want %q (code %q)", row.schema, cause, row.want, code)
			}
		})
	}
}
