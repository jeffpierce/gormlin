package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedEstimator struct {
	Authority
	estimate seam.ContextRequestEstimate
}

func (f fixedEstimator) EstimateNextRequest(context.Context, seam.ContextWindowTarget) (seam.ContextRequestEstimate, error) {
	return f.estimate, nil
}

// A native route that cannot resume its thread imports at most its history
// budget, so the meter's estimate of the next request is that import and its
// tools, never the whole saved transcript.
func TestNextRequestEstimateCountsTheNativeHistoryImport(t *testing.T) {
	window := contextbudget.Window{Tokens: 258400, Source: seam.ContextWindowSourceNativeProvider}
	target := contextwindow.Target{ConversationID: "conversation", Binding: &seam.BindingCoordinate{ModelBindingID: "binding", VendorModelID: "model"}}
	for _, c := range []struct {
		name         string
		mode         seam.ExecutionMode
		input, tools int64
		want         int64
	}{
		{"saved transcript far above the import budget", seam.ExecutionModeNativeAgent, 3401441, 12000, 129200 + 12000},
		{"saved transcript within the import budget", seam.ExecutionModeNativeAgent, 90000, 12000, 90000},
		{"a route the host replays in full is not bounded", seam.ExecutionModeOrdinary, 3401441, 12000, 3401441},
	} {
		deps := Deps{Authority: fixedEstimator{estimate: seam.ContextRequestEstimate{InputTokens: c.input, ToolTokens: c.tools, ExecutionMode: c.mode}}}
		got := nextRequestEstimate(context.Background(), deps, target, seam.ContextWindowMeasurement{ConversationID: "conversation"}, &window)
		if got.Status != seam.ContextStatusEstimated || got.InputTokens == nil || *got.InputTokens != c.want {
			t.Fatalf("%s: status=%s input=%v want %d", c.name, got.Status, got.InputTokens, c.want)
		}
	}
}
