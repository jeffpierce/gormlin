package palace

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

func TestPalaceProjectionDispatchesOnceAndPreservesLegacyReplay(t *testing.T) {
	registry := tools.NewRegistry()
	var seen tools.ToolCall
	registry.RegisterRich(palacememory.Definition(), func(_ context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		seen = call
		return tools.TextResult("memory result"), nil
	})
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	modelCatalog := ModelFacingDefinitions(registry.Definitions())
	if len(modelCatalog) != 1 || modelCatalog[0].Name != FamilyName {
		t.Fatalf("model catalog should advertise one Palace family: %+v", modelCatalog)
	}
	var enters, completions int
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
			enters++
			return func(context.Context) error { completions++; return nil }, nil
		},
	})
	result, err := registry.Run(ctx, tools.ToolCall{ID: "current-call", Name: FamilyName,
		Arguments: json.RawMessage(`{"area":"memory","request":{"action":"databases"}}`)})
	if err != nil || result.IsError || result.Content != "memory result" {
		t.Fatalf("projection result = %+v, %v", result, err)
	}
	if enters != 1 || completions != 1 {
		t.Fatalf("admission fence entered/completed %d/%d times, want 1/1", enters, completions)
	}
	if seen.ID != "current-call" || seen.Name != palacememory.FamilyName || string(seen.Arguments) != `{"action":"databases"}` {
		t.Fatalf("legacy handler saw %+v", seen)
	}
	// A retained tool call still names its original family. It is executable
	// through the same registry; the new provider catalog is a projection only.
	legacy, err := registry.Run(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}}), tools.ToolCall{ID: "historical-call",
		Name: palacememory.FamilyName, Arguments: json.RawMessage(`{"action":"databases"}`)})
	if err != nil || legacy.IsError || legacy.Content != "memory result" || seen.ID != "historical-call" {
		t.Fatalf("retained legacy call = %+v, %v; handler saw %+v", legacy, err, seen)
	}
}

func TestPalaceProjectionRejectsUnknownAreaAndKeepsFamilySchema(t *testing.T) {
	registry := tools.NewRegistry()
	registry.RegisterRich(palacememory.Definition(), func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		t.Fatal("unknown area reached legacy handler")
		return tools.ToolResult{}, nil
	})
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	var definition tools.ToolDefinition
	for _, candidate := range registry.Definitions() {
		if candidate.Name == FamilyName {
			definition = candidate
		}
	}
	if !strings.Contains(string(definition.InputSchema), `"request"`) ||
		!strings.Contains(definition.Description, "memory: ") {
		t.Fatalf("projection dropped area guidance: %s %s", definition.InputSchema, definition.Description)
	}
	result, err := registry.Run(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}}), tools.ToolCall{ID: "bad", Name: FamilyName,
		Arguments: json.RawMessage(`{"area":"missing","request":{"action":"databases"}}`)})
	if err != nil || !result.IsError || !strings.Contains(result.Content, "ERR-TOOL-UNKNOWN") {
		t.Fatalf("unknown area result = %+v, %v", result, err)
	}
}

func TestPalaceProjectionPreservesMountedRequestSchemas(t *testing.T) {
	memory := palacememory.Definition()
	registry := tools.NewRegistry()
	registry.RegisterRich(memory, func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.TextResult("memory"), nil
	})
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	var projected tools.ToolDefinition
	for _, candidate := range registry.Definitions() {
		if candidate.Name == FamilyName {
			projected = candidate
		}
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(projected.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	var properties map[string]json.RawMessage
	if err := json.Unmarshal(schema.Properties["request"], &properties); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(properties, mustObjectSchema(t, memory.InputSchema)) {
		t.Fatalf("single mounted area request schema changed: got %s, want %s", schema.Properties["request"], memory.InputSchema)
	}

	graph := palacegraph.Definition()
	registry.RegisterRich(graph, func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.TextResult("graph"), nil
	})
	if err := Register(registry); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range registry.Definitions() {
		if candidate.Name == FamilyName {
			projected = candidate
		}
	}
	if err := json.Unmarshal(projected.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	var request struct {
		AnyOf []map[string]json.RawMessage `json:"anyOf"`
	}
	if err := json.Unmarshal(schema.Properties["request"], &request); err != nil {
		t.Fatal(err)
	}
	if len(request.AnyOf) != 2 {
		t.Fatalf("request anyOf has %d branches, want 2", len(request.AnyOf))
	}
	for i, expectedArea := range []string{"memory", "graph"} {
		source := []tools.ToolDefinition{memory, graph}[i]
		branch := request.AnyOf[i]
		var title, description string
		if err := json.Unmarshal(branch["title"], &title); err != nil {
			t.Fatalf("branch %d title: %v", i, err)
		}
		if err := json.Unmarshal(branch["description"], &description); err != nil {
			t.Fatalf("branch %d description: %v", i, err)
		}
		if title != "Palace "+expectedArea+" request" || !strings.Contains(description, "Palace "+expectedArea+" area") {
			t.Fatalf("branch %d lacks area guidance: %v", i, branch)
		}
		delete(branch, "title")
		delete(branch, "description")
		if !reflect.DeepEqual(branch, mustObjectSchema(t, source.InputSchema)) {
			t.Fatalf("branch %d changed authoritative request schema", i)
		}
	}
}

func mustObjectSchema(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	return schema
}
