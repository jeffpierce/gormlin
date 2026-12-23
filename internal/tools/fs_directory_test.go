package tools_test

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A saved list or search call that says directory is told to say path before
// the rules, the operator or the agent's role are asked about the root it
// never named.
func TestOldDirectoryCallIsCorrectedBeforeAnyDecision(t *testing.T) {
	for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
		t.Run(string(level), func(t *testing.T) {
			eachWalk(t, func(f *decidedFixture, action string) {
				f.rule("fs", f.project, level)
				f.rule("fs."+action, f.at("work"), seam.PermissionAlwaysAllow)
				judged := 0
				f.whileJudged = func() func() { judged++; return func() {} }
				result := f.call("fs", map[string]any{"action": action, "directory": "work", "pattern": "needle"})
				if !result.IsError || !strings.HasPrefix(result.Content, "ERR-TOOL-PATH: ") || !strings.Contains(result.Content, "use path instead") {
					f.t.Errorf("old call: %s", result.Content)
				}
				if result.Failure == nil || result.Failure.Kind != tools.FailureRefused || result.Failure.Cause.Type != "argument_renamed" {
					f.t.Errorf("old call failure = %+v", result.Failure)
				}
				if judged != 0 || f.asked != 0 {
					f.t.Errorf("old call was judged %d times and asked %d times", judged, f.asked)
				}
				// The corrected call reaches the allowed folder without a card.
				if got := f.walk(action, "work"); !got.shown["work/open.txt"] || f.asked != 0 {
					f.t.Errorf("path call asked %d times: %s", f.asked, got.raw)
				}
			})
		})
	}
}

func TestOldDirectoryCallIsCorrectedForEveryRole(t *testing.T) {
	f := newDecidedFixture(t)
	ctx := tools.WithExecutionContext(t.Context(), tools.ExecutionContext{Admitted: &tools.AdmittedTools{Role: "worker"}})
	result, err := f.registry.Run(ctx, tools.ToolCall{ID: "call", Name: "fs", Arguments: []byte(`{"action":"list","directory":"a","pattern":"*"}`)})
	if err != nil || !strings.Contains(result.Content, "use path instead") {
		t.Fatalf("old call = %s, %v", result.Content, err)
	}
}
