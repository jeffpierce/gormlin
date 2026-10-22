package codex

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeCommandOutputAvailabilityStaysDistinct(t *testing.T) {
	cases := []struct {
		name, output, wantState, wantText string
	}{
		{name: "null", output: "null", wantState: "unavailable", wantText: "output unavailable from provider"},
		{name: "empty", output: `""`, wantState: "present_empty", wantText: "output="},
		{name: "present", output: `"NATIVE-OK-IRIS\r\n"`, wantState: "present", wantText: "NATIVE-OK-IRIS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(`{"type":"commandExecution","id":"item-1","command":"Write-Output","cwd":".","status":"completed","aggregatedOutput":` + tc.output + `,"exitCode":0}`)
			projection, supported, err := projectNativeItem(raw, 0, true)
			if err != nil || !supported {
				t.Fatalf("projection = %#v, supported=%v, err=%v", projection, supported, err)
			}
			if projection.outputState != tc.wantState {
				t.Fatalf("output state = %q, want %q", projection.outputState, tc.wantState)
			}
			text := projection.result.Content.Blocks[0].Text
			if !strings.Contains(text, tc.wantText) {
				t.Fatalf("result text = %q, want substring %q", text, tc.wantText)
			}
			if tc.name == "present" && projection.outputBytes != len("NATIVE-OK-IRIS\r\n") {
				t.Fatalf("output bytes = %d, want %d", projection.outputBytes, len("NATIVE-OK-IRIS\r\n"))
			}
		})
	}
}
