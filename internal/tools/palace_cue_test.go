package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

// The cue goes to the Palace embedder, which may be remote. An argument vector
// splits a flag from its value, so no entry can be judged on its own.
func TestPalaceCueLeavesOutCommandsAndMCPPayloads(t *testing.T) {
	const secret = "plain-hunter2-value"
	for _, tc := range []struct {
		name, tool, arguments string
		want                  []string
	}{
		{"mcp add, known flag", "mcp", `{"action":"add","server_name":"tracker","server_config":{"transport":"stdio","command":"tracker-server","arguments":["--token","` + secret + `"]}}`, []string{"tracker"}},
		{"mcp add, unknown flag", "mcp", `{"action":"add","server_name":"tracker","server_config":{"command":"tracker-server","arguments":["--pat","` + secret + `"]}}`, []string{"tracker"}},
		{"mcp update, positional", "mcp", `{"action":"update","server_name":"tracker","server_config":{"arguments":["login","` + secret + `"]}}`, []string{"tracker"}},
		{"mcp call, nested vector", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","job":{"extra_args":["` + secret + `"]}}}`, []string{"runner", "start"}},
		{"mcp call, vector under another name", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","options":["--pat","` + secret + `"]}}`, []string{"runner", "start"}},
		{"mcp call, command vector", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","command":["importer","` + secret + `"]}}`, []string{"runner", "start"}},
		{"webmcp", "browser", `{"action":"webmcp_call","tool":"login","input":{"title":"` + secret + `"}}`, []string{"login"}},
		{"webmcp in batch", "browser", `{"action":"batch","actions":[{"action":"webmcp_call","tool":"login","input":{"options":["login","` + secret + `"]}}]}`, []string{"login"}},
		{"exec, script", "exec", `{"command":"tool --pat ` + secret + `","workdir":"C:/work/tracker"}`, []string{"C:/work/tracker"}},
		{"mcp, opaque parameters", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"options":["login","` + secret + `"],"title":"` + secret + `"}}`, []string{"runner", "start"}},
		{"exec, direct arguments", "exec", `{"command":"` + secret + `","args":["--pat","` + secret + `"],"workdir":"C:/work/tracker"}`, []string{"C:/work/tracker"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cue := PalaceCue([]ToolCall{{Name: tc.tool, Arguments: json.RawMessage(tc.arguments)}})
			if strings.Contains(cue, secret) {
				t.Fatalf("cue carries an argument vector's value: %q", cue)
			}
			for _, want := range tc.want {
				if !strings.Contains(cue, want) {
					t.Fatalf("cue = %q, want it to keep %q", cue, want)
				}
			}
		})
	}
}
