package palacemaintenance

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAuditCarriesForkCompletenessInNestedToolResult(t *testing.T) {
	service := &recordingMaintenance{audit: seam.PalaceMaintenanceAudit{
		Database: "main", State: "ready", Authority: seam.PalaceMaintenanceAuthorityFindings{
			ForkHeadsComplete: false, ForkHeadCycles: 1, ForkHeadSkippedSourceRows: 2,
		},
	}}
	result, err := callMaintenance(t, service, `{"action":"audit","database":"main"}`)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err = json.Unmarshal([]byte(result.Content), &raw); err != nil {
		t.Fatal(err)
	}
	var audit map[string]json.RawMessage
	if err = json.Unmarshal(raw["audit"], &audit); err != nil {
		t.Fatal(err)
	}
	var authority map[string]json.RawMessage
	if err = json.Unmarshal(audit["authority"], &authority); err != nil {
		t.Fatal(err)
	}
	if string(authority["fork_heads_complete"]) != "false" || string(authority["fork_head_cycles"]) != "1" || string(authority["fork_head_skipped_source_rows"]) != "2" {
		t.Fatalf("incomplete fork evidence was not returned: %s", result.Content)
	}
}
