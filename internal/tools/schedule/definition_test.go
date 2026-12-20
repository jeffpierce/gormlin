package schedule

import (
	"encoding/json"
	"testing"
)

// The schedule tool's schema is mounted at startup; a schema that does not
// parse makes Gormlin panic while mounting the agents family (observed on
// Windows CI run 50578203865: a missing comma after the trigger_selector
// property). This guards the one wire surface the host parses by hand.
func TestScheduleDefinitionSchemaIsValidJSON(t *testing.T) {
	def := Definition()
	if !json.Valid(def.InputSchema) {
		t.Fatalf("schedule schema is not valid JSON: %s", def.InputSchema)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if _, ok := schema.Properties["trigger_selector"]; !ok {
		t.Fatal("the schema lost its trigger_selector property")
	}
}
