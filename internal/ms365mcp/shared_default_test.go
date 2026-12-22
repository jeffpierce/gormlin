package ms365mcp

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Entries as gormlin.json or the settings store holds them: the shared key is
// absent from every entry saved before it existed.
func TestShareUnsetEntries(t *testing.T) {
	const script = `C:\\Users\\kit\\AppData\\Local\\Gormlin-mcp\\ms365\\pkg\\node_modules\\@softeria\\ms-365-mcp-server\\dist\\index.js`
	for _, tc := range []struct {
		name, entry string
		shared, set bool
	}{
		{"setup entry saved before the setting", `{"name":"ms365","transport":"stdio","command":"node","arguments":["` + script + `","--org-mode"]}`, true, true},
		{"renamed entry", `{"name":"work-mail","transport":"stdio","command":"node","arguments":["/home/kit/.gormlin-mcp/ms365/pkg/node_modules/@softeria/ms-365-mcp-server/dist/index.js"]}`, true, true},
		{"npm name", `{"name":"mail","transport":"stdio","command":"npx","arguments":["-y","@softeria/ms-365-mcp-server@0.182.2"]}`, true, true},
		{"token cache", `{"name":"mail","transport":"stdio","command":"wrapper","environment":{"MS365_MCP_TOKEN_CACHE_PATH":"x"}}`, true, true},
		{"explicitly not shared", `{"name":"ms365","transport":"stdio","command":"node","arguments":["` + script + `"],"shared":false}`, false, false},
		{"explicitly shared", `{"name":"ms365","transport":"stdio","command":"node","arguments":["` + script + `"],"shared":true}`, true, false},
		{"only the name", `{"name":"ms365","transport":"stdio","command":"node","arguments":["other.js"]}`, false, false},
		{"another package", `{"name":"x","transport":"stdio","command":"npx","arguments":["@softeria/ms-365-mcp-server-fork"]}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved seam.MCPServerConfig
			if err := json.Unmarshal([]byte(tc.entry), &saved); err != nil {
				t.Fatal(err)
			}
			in := []seam.MCPServerConfig{saved}
			out, names := ShareUnsetEntries(in)
			if out[0].SharesSession() != tc.shared || slices.Contains(names, saved.Name) != tc.set {
				t.Fatalf("shared=%t set=%v, want %t %t", out[0].SharesSession(), names, tc.shared, tc.set)
			}
			if tc.set && in[0].Shared != nil {
				t.Fatal("the saved configuration was changed")
			}
		})
	}
}
