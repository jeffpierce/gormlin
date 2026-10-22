package toolface

// families_graph_context_test.go — W-native; no quarry provenance. Targeted
// regression cover for the FamilyDeps.GraphContext field ruling 23 needs, and for
// the one rule that distinguishes it from CrosslinkQuery/CrosslinkMutation: the
// graph context service is NOT required to mount palace_graph.
//
// docs/claude-code-palace-2d-result-2026-09-22.md records the gap this closes as "no
// GraphContext field anywhere". Getting the field back is not enough; wiring it as a
// mount requirement would withdraw a family that has three working actions from
// every host whose graph-context projection is unwired, which is the opposite of the
// per-block degradation the contract asks for.

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
)

type stubFaceGraphContext struct{}

func (stubFaceGraphContext) GraphContext(context.Context,
	seam.PalaceGraphContextQuery) (seam.PalaceGraphContextReply, error) {
	return seam.PalaceGraphContextReply{}, nil
}

func (stubFaceGraphContext) ExpandGraph(context.Context,
	seam.PalaceGraphExpandQuery) (seam.PalaceGraphExpandReply, error) {
	return seam.PalaceGraphExpandReply{}, nil
}

// A face with the Store and no graph-context projection still serves palace_graph.
// The two new actions report their own unavailability at call time, which
// internal/tools/palacegraph/context_test.go asserts at the value level.
func TestPalaceGraphMountsWithoutAGraphContextService(t *testing.T) {
	registry, mounted, unavailable := MountFamilies([]string{palacegraph.FamilyName},
		FamilyDeps{GraphQuery: stubGraphReader{}, GraphMutation: stubGraphWriter{}})

	if len(mounted) != 1 || mounted[0] != palacegraph.FamilyName {
		t.Fatalf("mounted = %v, want just %s: a nil context projection must not withdraw the family",
			mounted, palacegraph.FamilyName)
	}
	if len(unavailable) != 0 {
		t.Fatalf("unavailable = %v, want none", unavailable)
	}
	if registry == nil || len(registry.Definitions()) != 1 {
		t.Fatal("the family was reported mounted but is not in the registry")
	}
}

// With the projection wired, the family mounts the same way and the served schema
// carries all five actions — the listing an operator and a model both read.
func TestPalaceGraphServesFiveActionsWhenTheProjectionIsWired(t *testing.T) {
	_, mounted, unavailable := MountFamilies([]string{palacegraph.FamilyName},
		FamilyDeps{GraphQuery: stubGraphReader{}, GraphMutation: stubGraphWriter{},
			GraphContext: stubFaceGraphContext{}})
	if len(mounted) != 1 || len(unavailable) != 0 {
		t.Fatalf("mounted = %v, unavailable = %v, want the family mounted alone", mounted, unavailable)
	}
	schema := string(palacegraph.Definition().InputSchema)
	for _, action := range []string{`"query"`, `"link"`, `"unlink"`, `"context"`, `"expand"`} {
		if !strings.Contains(schema, action) {
			t.Errorf("the served schema does not offer action %s: %s", action, schema)
		}
	}
}

// The mount requirement is the Store's two halves, so a face missing either one
// still reports the family unavailable rather than mounting a handler that would
// panic — unchanged by the new field.
func TestPalaceGraphStillNeedsTheStoreHalvesToMount(t *testing.T) {
	for name, deps := range map[string]FamilyDeps{
		"no query":    {GraphMutation: stubGraphWriter{}, GraphContext: stubFaceGraphContext{}},
		"no mutation": {GraphQuery: stubGraphReader{}, GraphContext: stubFaceGraphContext{}},
	} {
		_, mounted, unavailable := MountFamilies([]string{palacegraph.FamilyName}, deps)
		if len(mounted) != 0 {
			t.Errorf("%s: mounted = %v, want none", name, mounted)
		}
		if len(unavailable) != 1 || unavailable[0] != palacegraph.FamilyName {
			t.Errorf("%s: unavailable = %v, want the family reported once", name, unavailable)
		}
	}
}
