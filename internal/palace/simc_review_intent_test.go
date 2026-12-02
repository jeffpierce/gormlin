package palace

// simc_review_intent_test.go — R6, Jeff 2026-12-01 14:00 PT ("Hide on
// current"): palace graph context, expand and query called directly hide an
// archived memory under intent=current (the default) and return it, marked
// archived, under intent=historical. The seed reaches one archived memory by a
// semantic row and one by a citation row. Requests are decoded from JSON, as
// the tool does, so this compiles on 35e97d803, where intent is ignored by
// context and query and expand walks archived memories, and fails there.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcDecode(t *testing.T, raw string, target any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		t.Fatal(err)
	}
}

func TestDirectGraphReadsHideArchivedOnCurrentShowOnHistorical(t *testing.T) {
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	seed := simcSave(t, store, "seed", "seed notes", false)
	semantic := simcSave(t, store, "old semantic", "retired by link", true)
	cited := simcSave(t, store, "old cited", "retired by citation", true)
	live := simcSave(t, store, "live", "kept", false)
	simcLink(t, store, seed, semantic, RelationRelatesTo)
	simcAddStoredEdge(t, store, seed, cited, RelationReferences, EdgeClassCitation)
	simcLink(t, store, seed, live, RelationRelatesTo)
	svc := NewGraphContextService(store, slog.New(slog.DiscardHandler))
	archived := map[int64]bool{semantic: true, cited: true}

	for _, intent := range []string{"", "current", "historical"} {
		show := intent == "historical"
		field := ""
		if intent != "" {
			field = fmt.Sprintf(`,"intent":%q`, intent)
		}

		var cq seam.PalaceGraphContextQuery
		simcDecode(t, fmt.Sprintf(`{"database":"main","seed_ids":[%d],"depth":2,"mode":"full"%s}`, seed, field), &cq)
		reply, err := svc.GraphContext(ctx, cq)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int64]bool{}
		for _, node := range reply.Nodes {
			seen[node.MemoryID] = true
			if archived[node.MemoryID] != node.IsArchived {
				t.Fatalf("intent %q: node %d is_archived %v", intent, node.MemoryID, node.IsArchived)
			}
		}
		for _, edge := range reply.Edges {
			if !show && (archived[edge.Source] || archived[edge.Target]) {
				t.Fatalf("intent %q: context edge %+v reaches an archived memory", intent, edge)
			}
		}
		if seen[semantic] != show || seen[cited] != show || !seen[live] {
			t.Fatalf("intent %q: context nodes %v, want archived shown=%v and live present", intent, seen, show)
		}

		var eq seam.PalaceGraphExpandQuery
		simcDecode(t, fmt.Sprintf(`{"database":"main","seed_ids":[%d],"fanout_cap":16,"visited_node_cap":64%s}`, seed, field), &eq)
		expand, err := svc.ExpandGraph(ctx, eq)
		if err != nil {
			t.Fatal(err)
		}
		reached := map[int64]bool{}
		for _, path := range expand.Paths {
			for _, id := range []int64{semantic, cited, live} {
				if strings.HasSuffix(path.Node, fmt.Sprintf("/%d", id)) {
					reached[id] = true
				}
			}
		}
		if reached[semantic] != show || reached[cited] != show || !reached[live] {
			t.Fatalf("intent %q: expand reached %v, want archived reached=%v and live reached", intent, reached, show)
		}

		var qq seam.PalaceGraphQuery
		simcDecode(t, fmt.Sprintf(`{"database":"main","memory_id":%d%s}`, seed, field), &qq)
		page, err := store.QueryGraph(ctx, qq)
		if err != nil {
			t.Fatal(err)
		}
		listed := map[int64]bool{}
		for _, edge := range page.Edges {
			listed[edge.Target.ID] = true
			if archived[edge.Target.ID] != edge.Target.Archived {
				t.Fatalf("intent %q: query endpoint %d archived=%v", intent, edge.Target.ID, edge.Target.Archived)
			}
		}
		wantTotal := 1
		if show {
			wantTotal = 3
		}
		if listed[semantic] != show || listed[cited] != show || !listed[live] || page.Total != wantTotal {
			t.Fatalf("intent %q: query listed %v total %d, want archived listed=%v total %d", intent, listed, page.Total, show, wantTotal)
		}
	}
	// memory get is unaffected (jeff:210).
	if m, err := store.Get(ctx, "main", semantic); err != nil || !m.IsArchived {
		t.Fatalf("archived memory get = %+v, %v", m, err)
	}
}
