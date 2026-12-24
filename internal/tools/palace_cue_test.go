package tools

import (
	"encoding/json"
	"strings"
	"testing"
)

// The cue goes to the Palace embedder, which may be remote. An argument vector
// splits a flag from its value, so no entry can be judged on its own.
func TestPalaceCueLeavesOutArgumentVectors(t *testing.T) {
	const secret = "plain-hunter2-value"
	for _, tc := range []struct {
		name, tool, arguments string
		want                  []string
	}{
		{"mcp add, known flag", "mcp", `{"action":"add","server_name":"tracker","server_config":{"transport":"stdio","command":"tracker-server","arguments":["--token","` + secret + `"]}}`, []string{"tracker", "tracker-server"}},
		{"mcp add, unknown flag", "mcp", `{"action":"add","server_name":"tracker","server_config":{"command":"tracker-server","arguments":["--pat","` + secret + `"]}}`, []string{"tracker", "tracker-server"}},
		{"mcp update, positional", "mcp", `{"action":"update","server_name":"tracker","server_config":{"arguments":["login","` + secret + `"]}}`, []string{"tracker"}},
		{"mcp call, nested vector", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","job":{"extra_args":["` + secret + `"]}}}`, []string{"runner", "nightly import"}},
		{"mcp call, vector under another name", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","options":["--pat","` + secret + `"]}}`, []string{"runner", "nightly import"}},
		{"mcp call, command vector", "mcp", `{"action":"call","server":"runner","tool":"start","arguments":{"title":"nightly import","command":["importer","` + secret + `"]}}`, []string{"runner", "nightly import"}},
		{"exec, direct arguments", "exec", `{"command":"tracker-cli","args":["--pat","` + secret + `"],"workdir":"C:/work/tracker"}`, []string{"tracker-cli", "C:/work/tracker"}},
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

// Lists that are not argument vectors still say what the call is about.
func TestPalaceCueKeepsOrdinaryLists(t *testing.T) {
	cue := PalaceCue([]ToolCall{{Name: "mcp", Arguments: json.RawMessage(`{"action":"call","server":"tracker","tool":"create","arguments":{"labels":["release notes","- windows installer"]}}`)}})
	for _, want := range []string{"release notes", "windows installer"} {
		if !strings.Contains(cue, want) {
			t.Fatalf("cue = %q, want it to keep %q", cue, want)
		}
	}
}
