// ported from gormlin-app internal/mcp/server/tools_list_no_truncation_test.go
// and internal/mcp/server/tools_list_schema_drop_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the real served set is W's four Palace families' own
// ToolDefinition constructors rather than the quarry's two palace Tool
// constructors, and the drop branch fires on an InputSchema that is not valid
// JSON rather than on a Schema() that will not marshal — the same defect one
// step earlier in W's pipeline, since W marshals a schema at registration.
// divergences: none; both files' assertions are kept, including the loud-drop
// counter and its negative baseline.
package toolface

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
)

// The invariant this enforces FOREVER: no served description may ever be
// shorter than the family's own registered Description. Not "matches the
// current 2000-byte trim" — that pinned a self-inflicted truncation with no
// established external justification (see TrimDescription's comment in
// tools_list.go: one commit introduced the 2KB claim, nothing cited a spec, a
// client changelog or a reproduction against a real client, and measuring it
// showed a real tool's served manual losing a whole documented action).
//
// This drives the four REAL Palace family definitions, not synthetic fixtures,
// so it regresses the moment any family description is trimmed on the wire.
func TestHandleToolsList_RealPalaceFamilyDescriptionsServedInFull(t *testing.T) {
	real := []tools.ToolDefinition{
		palacememory.Definition(),
		palacegraph.Definition(),
		palacesemantic.Definition(),
		palaceindex.Definition(),
	}
	registry := tools.NewRegistry()
	sourceByName := make(map[string]string, len(real))
	names := make([]string, 0, len(real))
	for _, def := range real {
		sourceByName[def.Name] = def.Description
		names = append(names, def.Name)
		registry.RegisterRich(def, func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
			return tools.TextResult("descriptions only; this test never dispatches"), nil
		})
	}
	s := New(Options{Registry: registry, Label: testFaceLabel, Families: names})

	var list ToolsListResult
	decodeResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &list)

	t.Logf("denominator: %d real Palace family definitions registered, %d served, comparing served-vs-source bytes for each",
		len(real), len(list.Tools))
	if len(list.Tools) != len(real) {
		t.Fatalf("served tool count (%d) does not match registered count (%d) — a family vanished from tools/list", len(list.Tools), len(real))
	}

	compared := 0
	for _, served := range list.Tools {
		source, ok := sourceByName[served.Name]
		if !ok {
			t.Errorf("served tool %q was never registered by this test", served.Name)
			continue
		}
		compared++
		if len(served.Description) < len(source) {
			t.Errorf("SERVED description for %q lost content: source is %d bytes, served is %d bytes — the served tool manual no longer documents everything the family promises",
				served.Name, len(source), len(served.Description))
			continue
		}
		if served.Description != source {
			t.Errorf("served description for %q differs from source despite equal length: bug, not truncation", served.Name)
		}
	}
	if compared != len(real) {
		t.Fatalf("only compared %d of %d real families — the guard did not examine the full set", compared, len(real))
	}
}

// A definition whose schema is not valid JSON must still be dropped from
// tools/list (so the remaining tools stay usable), but the drop must be
// OBSERVABLE: counted, not a bare `continue` that leaves zero trace. The
// healthy sibling must still be served.
func TestHandleToolsList_InvalidSchemaIsDroppedLoudlyAndCounted(t *testing.T) {
	s := newTestServer(
		fakeFamily{name: "good_tool"},
		fakeFamily{name: "bad_tool", schema: `{"type":"object","broken":}`},
	)
	before := s.SchemaMarshalDrops()

	var list ToolsListResult
	decodeResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &list)

	if len(list.Tools) != 1 {
		t.Fatalf("expected exactly 1 tool to survive (good_tool), got %d: %+v", len(list.Tools), list.Tools)
	}
	if list.Tools[0].Name != "good_tool" {
		t.Fatalf("expected the survivor to be good_tool, got %q", list.Tools[0].Name)
	}
	if got := s.SchemaMarshalDrops(); got != before+1 {
		t.Fatalf("SchemaMarshalDrops: got %d, want %d (before+1) — the drop must be counted, not silent", got, before+1)
	}
}

// The negative baseline: a tools/list where every schema parses must serve every
// tool AND leave the counter completely unchanged. Without this, a counter that
// always increments would look identical to a working one.
func TestHandleToolsList_HealthySchemasDoNotIncrementDropCounter(t *testing.T) {
	s := newTestServer(
		fakeFamily{name: "alpha"},
		fakeFamily{name: "beta", description: "has an explicit clean schema", schema: `{"type":"object","properties":{"q":{"type":"string"}}}`},
	)
	before := s.SchemaMarshalDrops()

	var list ToolsListResult
	decodeResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &list)

	if len(list.Tools) != 2 {
		t.Fatalf("expected both healthy tools to be served, got %d: %+v", len(list.Tools), list.Tools)
	}
	if got := s.SchemaMarshalDrops(); got != before {
		t.Fatalf("healthy tools/list must not move SchemaMarshalDrops: before=%d after=%d", before, got)
	}
}
