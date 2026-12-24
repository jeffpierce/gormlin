package child

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func effortRoute(levels map[string]bool) *seam.RouteModelCoordinate {
	route := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{VendorModelID: "model-x"}}
	if levels == nil {
		return route
	}
	capability := &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}}
	for name, ok := range levels {
		supported := ok
		capability.Levels[name] = seam.ModelCapabilitySupport{Supported: &supported}
	}
	route.Capabilities = &seam.ModelCapabilities{Effort: capability}
	return route
}

func TestCheckSpawnEffort(t *testing.T) {
	levels := map[string]bool{"low": true, "high": true, "xhigh": true, "max": false}
	if err := seam.CheckRouteEffort("", effortRoute(levels)); err != nil {
		t.Fatalf("empty effort keeps the default: %v", err)
	}
	if err := seam.CheckRouteEffort("xhigh", effortRoute(levels)); err != nil {
		t.Fatalf("supported level refused: %v", err)
	}
	err := seam.CheckRouteEffort("ultra", effortRoute(levels))
	if err == nil || !strings.Contains(err.Error(), "supported: high, low, xhigh") || !strings.Contains(err.Error(), "model-x") {
		t.Fatalf("unknown level: got %v", err)
	}
	if err = seam.CheckRouteEffort("max", effortRoute(levels)); err == nil || !strings.Contains(err.Error(), `"max"`) {
		t.Fatalf("level reported unsupported must be refused: got %v", err)
	}
	if err = seam.CheckRouteEffort("high", effortRoute(nil)); err != nil {
		t.Fatalf("a model with no reported levels cannot be checked: %v", err)
	}
	off := false
	route := effortRoute(nil)
	route.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Supported: &off}}
	if err = seam.CheckRouteEffort("high", route); err == nil || !strings.Contains(err.Error(), "no effort control") {
		t.Fatalf("model without effort control: got %v", err)
	}
}

// The spawn_agent mount is cut from the child schema by SpawnFields, so effort
// has to be in both or the tool refuses it as an unknown field.
func TestSpawnSchemaCarriesEffort(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if _, ok := schema.Properties["effort"]; !ok {
		t.Fatal("child schema has no effort property")
	}
	found := false
	for _, field := range SpawnFields {
		found = found || field == "effort"
	}
	if !found {
		t.Fatal("SpawnFields does not mount effort on spawn_agent")
	}
	var p params
	if err := json.Unmarshal([]byte(`{"action":"spawn","standing_agent_id":"a","input":"x","effort":"high"}`), &p); err != nil || p.Effort != "high" {
		t.Fatalf("params did not decode effort: %v %q", err, p.Effort)
	}
}
