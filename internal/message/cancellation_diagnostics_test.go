package message

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type qualifiedDispatchFailure struct{ cause seam.UnderlyingCause }

func (e qualifiedDispatchFailure) Error() string                       { return "provider preparation failed" }
func (e qualifiedDispatchFailure) DispatchCause() seam.UnderlyingCause { return e.cause }

func TestDispatchCausePreservesQualifiedProviderPreparationCause(t *testing.T) {
	err := qualifiedDispatchFailure{cause: seam.UnderlyingCause{
		Source: "provider.codex.context", Type: "context_projection_failed",
		Message: `codex context: unsupported content block "audio" at historical_messages[14].response.blocks[2].tool_result.content.blocks[2]`,
	}}
	got := dispatchCause(errors.Join(errors.New("wrapped"), err), nil)
	if got == nil || got.Source != "provider.codex.context" || got.Type != "context_projection_failed" || got.Message != err.cause.Message {
		t.Fatalf("qualified provider cause was flattened: %#v", got)
	}
}

func TestHostToolContextPreservesAdapterDeadlineCause(t *testing.T) {
	dispatchCtx := context.Background()
	adapterCtx, stop := context.WithCancelCause(context.Background())
	merged, cancel := hostToolContext(dispatchCtx, adapterCtx)
	defer cancel()
	stop(context.DeadlineExceeded)
	<-merged.Done()
	if !errors.Is(context.Cause(merged), context.DeadlineExceeded) {
		t.Fatalf("merged cause = %v", context.Cause(merged))
	}
}
