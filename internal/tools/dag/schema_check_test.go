package dag

import (
	"encoding/json"
	"testing"
)

// The tool schema is one JSON document the provider receives; a pool or a full
// route are both valid task route_model values.
func TestDefinitionSchemaIsValidJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(Definition().InputSchema, &v); err != nil {
		t.Fatalf("dag tool schema is not valid JSON: %v", err)
	}
}
