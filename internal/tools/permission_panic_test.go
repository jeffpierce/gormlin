package tools

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"testing"
)

type panicPrompt struct{ PermissionAuthority }

func (panicPrompt) Ask(context.Context, toolperm.Request, toolperm.Verdict, string) (toolperm.Decision, error) {
	panic("ask failed")
}
func TestPermissionPanicReleasesWait(t *testing.T) {
	releases := 0
	execution := ExecutionContext{AcceptedOrigin: &seam.AcceptedOrigin{}, EnterTool: func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { releases++; return nil }, nil
	}}
	defer func() {
		if got := recover(); got != "ask failed" || releases != 1 {
			t.Fatalf("panic=%v releases=%d", got, releases)
		}
	}()
	settlePermission(context.Background(), panicPrompt{}, execution, ToolCall{ID: "call"}, toolperm.Request{Subjects: []string{"fs.read"}}, toolperm.Verdict{Outcome: toolperm.Ask})
}
