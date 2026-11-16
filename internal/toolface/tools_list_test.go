// ported from the earlier implementation's no-truncation and schema-drop tests.
// ported 2026-09-21
// seam adaptation: the real served set is Gormlin's four Palace families' own
// ToolDefinition constructors rather than the earlier two palace Tool
// constructors, and the drop branch fires on an InputSchema that is not valid
// JSON rather than on a Schema() that will not marshal — the same defect one
// step earlier in Gormlin's pipeline, since Gormlin marshals a schema at registration.
// divergences: none; both files' assertions are kept, including the loud-drop
// counter and its negative baseline.
package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
)

// The invariant this enforces FOREVER: no served description may ever be
// shorter than the family's own registered Description. Not "matches the
// current 2000-byte trim" — that pinned a self-inflicted truncation with no
// established external justification (the 2KB claim was never cited to a
// spec, a client changelog or a reproduction against a real client, and
// measuring it showed a real tool's served manual losing a whole documented action).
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

func advertisedNames(defs []tools.ToolDefinition) string {
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		names = append(names, def.Name)
	}
	return strings.Join(names, ",")
}

// advertised lists the role's tools in name order with each description and
// schema exactly as registered, and re-reads the role for every list.
func TestAdvertised_RoleNarrowedNameSortedAndVerbatim(t *testing.T) {
	const schema = `{"type":"object","properties":{"limit":{"type":"integer","maximum":9007199254740993}}}`
	s := newTestServer(
		fakeFamily{name: "gamma", description: "third", schema: schema},
		fakeFamily{name: "alpha", description: strings.Repeat("a long manual line. ", 200), schema: schema},
		fakeFamily{name: "beta", description: "second", schema: schema},
	)
	defs, err := s.advertised(context.Background())
	if err != nil || advertisedNames(defs) != "alpha,beta,gamma" {
		t.Fatalf("advertised = %s, %v; want alpha,beta,gamma", advertisedNames(defs), err)
	}
	for _, def := range defs {
		if string(def.InputSchema) != schema {
			t.Errorf("%s schema changed on the way out: %s", def.Name, def.InputSchema)
		}
	}
	if defs[0].Description != strings.Repeat("a long manual line. ", 200) {
		t.Errorf("alpha description was altered: %d bytes", len(defs[0].Description))
	}
	s.opts.RoleTools = func(_ context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
		return tools.ResolveAdmitted(role, []string{"gamma", "alpha"}, registry.Definitions())
	}
	if defs, err = s.advertised(context.Background()); err != nil || advertisedNames(defs) != "alpha,gamma" {
		t.Fatalf("role-narrowed advertised = %s, %v; want alpha,gamma", advertisedNames(defs), err)
	}
	s.opts.RoleTools = func(context.Context, string, *tools.Registry) (*tools.AdmittedTools, error) {
		return nil, errors.New("agents database unavailable")
	}
	_, err = s.advertised(context.Background())
	var wire *jsonrpc.Error
	if !errors.As(err, &wire) || wire.Code != jsonrpc.CodeInternalError ||
		wire.Message != "tool face could not resolve the tools its role grants: agents database unavailable" {
		t.Fatalf("unresolvable role: %v", err)
	}
}

// Every schema MCP cannot carry is dropped from the list with a warning that
// names the face, the tool and the cause, and the counter moves once per drop.
// A defective schema no longer fails a role-narrowed list for every other tool.
func TestAdvertised_UnservableSchemasAreDroppedLoudly(t *testing.T) {
	var logs bytes.Buffer
	defective := map[string]string{
		"bad_json":    `{"type":"object","broken":}`,
		"array":       `[]`,
		"null_schema": `null`,
		"string_type": `{"type":"string"}`,
		"no_type":     `{"properties":{}}`,
	}
	families := []fakeFamily{{name: "good"}}
	for name, schema := range defective {
		families = append(families, fakeFamily{name: name, schema: schema})
	}
	s := runCallFace(&logs, families...)
	before := s.SchemaMarshalDrops()
	defs, err := s.advertised(context.Background())
	if err != nil || advertisedNames(defs) != "good" {
		t.Fatalf("advertised = %s, %v; want only good", advertisedNames(defs), err)
	}
	if got := s.SchemaMarshalDrops(); got != before+int64(len(defective)) {
		t.Fatalf("drop counter moved %d, want %d", got-before, len(defective))
	}
	warned := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil || record["msg"] != "tool dropped from tools/list: its input schema cannot be served" {
			continue
		}
		if record["level"] != "WARN" || record["face"] != testFaceLabel || record["cause"] == "" || record["schema_drops_total"] == nil {
			t.Errorf("drop record lacks level, face, cause or count: %+v", record)
		}
		tool, _ := record["tool"].(string)
		warned[tool] = true
	}
	for name := range defective {
		if !warned[name] {
			t.Errorf("no warning names dropped tool %s: %s", name, logs.String())
		}
	}
	s.opts.RoleTools = func(_ context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
		return tools.ResolveAdmitted(role, []string{"good", "bad_json"}, registry.Definitions())
	}
	// Baseline: narrowing the set with the defective schema still in it fails
	// for every tool, which is what dropping it first prevents.
	admitted, err := s.admitted(context.Background(), s.familiesNow().registry)
	if err != nil || admitted == nil {
		t.Fatalf("role did not resolve: %v", err)
	}
	if _, err := admitted.FilterDefinitions(s.ServedTools()); err == nil {
		t.Fatal("narrowing the unfiltered set succeeded; this test no longer shows what the early drop prevents")
	}
	if defs, err = s.advertised(context.Background()); err != nil || advertisedNames(defs) != "good" {
		t.Fatalf("role-narrowed list with a defective schema = %s, %v; want good", advertisedNames(defs), err)
	}
}
