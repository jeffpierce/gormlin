package codex

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeCompactionQualificationSeparatesImportFromObservedCompaction(t *testing.T) {
	home, err := seam.NewCodexNativeHomeAffinity("account", "home", 1)
	if err != nil {
		t.Fatal(err)
	}
	source := seam.ProviderSession{ProviderSessionID: "thread-old", ProviderTurnID: "turn-old"}
	remote := seam.RemoteContinuation{ThreadID: source.ProviderSessionID, TurnID: "newer-turn", TurnStatus: "completed", Complete: true}
	for _, mode := range []string{seam.ContinuationImport, seam.ContinuationEmpty, seam.ContinuationResume} {
		t.Run(mode, func(t *testing.T) {
			decision := seam.ContinuationDecision{Mode: mode, NativeHome: home, Reason: "test"}
			if mode == seam.ContinuationResume {
				remote.TurnID = source.ProviderTurnID
				decision.Session = &source
			} else {
				decision.Session = nil
				remote.TurnID = "newer-turn"
			}
			control := &seam.ContinuationControl{Authorize: func(context.Context, seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
				return decision, nil
			}}
			result, err := qualifyNativeCompactionDecision(context.Background(), seam.DispatchRequest{Continuation: control}, source, home, remote)
			if err != nil {
				t.Fatal(err)
			}
			if result.Decision.Mode != mode || result.Observation != nil {
				t.Fatalf("qualification result=%#v", result)
			}
			if mode != seam.ContinuationResume && result.Decision.Session != nil {
				t.Fatalf("import retained old session: %#v", result.Decision.Session)
			}
		})
	}
}
