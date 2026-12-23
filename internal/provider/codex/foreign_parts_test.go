package codex

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A chat moved to Codex starts a new thread from the saved conversation. That
// packet is the saved blocks as JSON, so a part left on a block would travel.
func TestChatFromAnotherProviderContinuesOnCodex(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: managedRouteTypeID, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeNativeAgent}
	for _, sources := range [][]string{{"gemini"}, {"openai"}, {"anthropic"}, switchtest.Sources} {
		t.Run(strings.Join(sources, "+"), func(t *testing.T) {
			req := switchtest.Request(binding, sources...)
			req.NativeThreadSeedPrepared = true
			inputs, report, err := buildBoundedContextInputs(context.Background(), req, codexFrameBytes)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if len(inputs) != 1 {
				t.Fatalf("%d inputs, want one text packet", len(inputs))
			}
			// The packet quotes tool arguments and results as they are saved.
			switchtest.CheckForeign(t, inputs[0].Text, sources...)
			if sources[0] == "gemini" && report.HistoryPartsOmitted != 5 {
				t.Errorf("omitted parts = %d, want 5", report.HistoryPartsOmitted)
			}
			if req.History.Entries[0].WorkingTurns.Turns[1].Content.Blocks[0].ProviderPart == nil {
				t.Error("the saved history was changed")
			}
		})
	}
}
