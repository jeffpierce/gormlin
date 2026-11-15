package ollama

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The text tool protocol is how a model without Ollama's "tools" capability
// acts. The fenced case is what gemma3:1b actually answered
// against Ollama 0.40.4 in the live witness.
func TestTextToolFilterRecognizesCallsAcrossShapes(t *testing.T) {
	definitions := []seam.ToolDefinition{
		{Name: "clock", InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "add", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
	for _, tc := range []struct {
		name        string
		chunks      []string
		wantVisible string
		wantCalls   []string
	}{
		{name: "tagged call split across chunks", chunks: []string{"Let me check.<tool_", "call>\n{\"name\":\"clock\",\"arguments\":{}}\n</tool", "_call>"},
			wantVisible: "Let me check.", wantCalls: []string{"clock"}},
		{name: "fenced bare call with stray close tag", chunks: []string{"```json\n{\"name\": \"clock\",", "\"arguments\": {}}\n</tool_call>\n```"},
			wantCalls: []string{"clock"}},
		{name: "bare JSON that names no offered tool stays text", chunks: []string{"{\"answer\": 42}"},
			wantVisible: "{\"answer\": 42}"},
		{name: "unclosed tagged call at the end", chunks: []string{"<tool_call>{\"name\":\"add\",\"arguments\":{\"a\":1,\"b\":2}}"},
			wantCalls: []string{"add"}},
		{name: "fenced tagged call leaves no stray fence", chunks: []string{"```json\n<tool_call>\n{\"name\":\"clock\",\"arguments\":{}}", "\n</tool_call>\n`", "``"},
			wantCalls: []string{"clock"}},
		{name: "prose after a call is kept", chunks: []string{"<tool_call>{\"name\":\"clock\",\"arguments\":{}}</tool_call>\nDone."},
			wantVisible: "Done.", wantCalls: []string{"clock"}},
		{name: "tool_call fence with an invented result", chunks: []string{"```tool_call\n{\"name\":\"clock\", \"arguments\": {}}\n```\n<tool_result>\nThere are 2:34:56 PM</tool_result>"},
			wantCalls: []string{"clock"}},
		{name: "tagged call then an invented result", chunks: []string{"<tool_call>{\"name\":\"clock\",\"arguments\":{}}</tool_call>", "\n\nOkay, here it is:\n\n```json\n<tool_result>\n{\"time\": \"13:14\"}\n</tool_result>"},
			wantVisible: "Okay, here it is:", wantCalls: []string{"clock"}},
		{name: "plain prose streams unchanged", chunks: []string{"It is ", "noon."}, wantVisible: "It is noon."},
		// An example call followed by prose is shown, never run.
		{name: "fenced call followed by prose is an example", chunks: []string{"```json\n{\"name\":\"add\",\"arguments\":{\"a\":1}}\n```", " That is how you would call it."},
			wantVisible: "```json\n{\"name\":\"add\",\"arguments\":{\"a\":1}}\n``` That is how you would call it."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTextToolFilter(definitions)
			var visible strings.Builder
			var bodies []string
			collect := func(parts []textToolPart) {
				for _, part := range parts {
					if part.call {
						bodies = append(bodies, part.text)
					} else {
						visible.WriteString(part.text)
					}
				}
			}
			for _, chunk := range tc.chunks {
				collect(f.push(chunk))
			}
			collect(f.finish())
			var names []string
			for _, body := range bodies {
				name, _, ok := parseTextToolCall(body)
				if !ok {
					t.Fatalf("unparsed call body %q", body)
				}
				names = append(names, name)
			}
			if visible.String() != tc.wantVisible || strings.Join(names, ",") != strings.Join(tc.wantCalls, ",") {
				t.Fatalf("visible=%q calls=%v, want visible=%q calls=%v", visible.String(), names, tc.wantVisible, tc.wantCalls)
			}
		})
	}
}
