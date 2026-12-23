package browser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The tab and navigation results carry what the agent acts on; ids and
// revisions stay in the log.
func TestAgentResultsOmitProvenance(t *testing.T) {
	nav := seam.BrowserNavigationReceipt{OperationID: "op", ToolCallID: "tc", Action: "navigate", Outcome: "issued",
		Completion: "command_issued", TargetID: "t", Generation: 4, Association: "not_correlated",
		ObservedState: seam.BrowserObservation{URL: "https://a.test/", Title: "A", Loading: true, HTTPStatus: 200, Revision: 9}}
	view := struct {
		TabChangeReceipt
		Navigation *navigationResult `json:"navigation,omitempty"`
	}{TabChangeReceipt: TabChangeReceipt{OperationID: "op", ToolCallID: "tc", Action: "close_tab", TabID: "1", Outcome: "done", Navigation: &nav}}
	n := viewNavigation(t.Context(), nav)
	view.Navigation = &n
	created := TabCreationReceipt{OperationID: "op", ParentOperationID: "parent", ToolCallID: "tc", ConfigRevision: seam.ConfigRevisionString("cfg"),
		Action: "new_tab", TabID: "2", Outcome: "issued"}
	for name, value := range map[string]any{"nav": n, "tab": view, "new_tab": created} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		banned := []string{"operation_id", "tool_call_id", "generation", "association", "revision", "config_revision"}
		if name == "new_tab" { // S4-11 moved only the ids and revision to the log
			banned = []string{"operation_id", "parent_operation_id", "tool_call_id", "config_revision"}
		}
		for _, banned := range banned {
			if strings.Contains(string(raw), banned) {
				t.Errorf("%s result carries %s: %s", name, banned, raw)
			}
		}
	}
	if n.URL != "https://a.test/" || !n.Loading || n.HTTPStatus != 200 {
		t.Fatalf("navigation view dropped what the agent acts on: %+v", n)
	}
}
