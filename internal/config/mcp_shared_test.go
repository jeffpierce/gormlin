package config

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A chosen "shared": false is not the same as no choice (a Microsoft 365 entry
// with no choice is shared), so it survives an edit, a save and the view.
func TestSharedFalseIsKeptAsChosen(t *testing.T) {
	var chosen seam.MCPServerConfig
	if err := json.Unmarshal([]byte(`{"name":"ms365","enabled":true,"transport":"stdio","command":"node","shared":false}`), &chosen); err != nil {
		t.Fatal(err)
	}
	updated, err := applyMCPServerItem([]seam.MCPServerConfig{{Name: "ms365", Transport: "stdio", Command: "node"}},
		editMCP("ms365", seam.MCPServerPatch{MCPServerConfig: chosen}))
	if err != nil {
		t.Fatal(err)
	}
	for what, value := range map[string]any{"saved": updated[0], "view": projectMCPServerViews(updated)[0]} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var back struct{ Shared *bool }
		if err := json.Unmarshal(raw, &back); err != nil || back.Shared == nil || *back.Shared {
			t.Fatalf("%s entry lost shared=false: %s (%v)", what, raw, err)
		}
	}
}
