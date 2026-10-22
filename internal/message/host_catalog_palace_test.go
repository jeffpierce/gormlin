package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

func TestHostCatalogAdvertisesOnePalaceFamily(t *testing.T) {
	registry := tools.NewRegistry()
	registry.RegisterRich(palacememory.Definition(), func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.TextResult("ok"), nil
	})
	registry.RegisterRich(tools.ClockDefinition(), func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.TextResult("ok"), nil
	})
	if err := palace.Register(registry); err != nil {
		t.Fatal(err)
	}
	definitions := copiedHostDefinitions(registry)
	if len(definitions) != 2 || definitions[0].Name != "clock" || definitions[1].Name != palace.FamilyName {
		t.Fatalf("host definitions = %+v", definitions)
	}
	if len(registry.Definitions()) != 3 {
		t.Fatalf("legacy Palace handler was removed from registry")
	}
}
