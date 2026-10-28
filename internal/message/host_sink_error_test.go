package message

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A sink error after a provider effect is Gormlin's failure, not "Anthropic is unavailable".
func TestSinkErrorAfterProviderEffectIsNotProviderUnavailable(t *testing.T) {
	binding := &seam.BindingCoordinate{RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}
	dispatchErr := fmt.Errorf("anthropic SSE content.delta error: %w", asHostSink(errors.New("frame exceeds bound")))
	typed := outcome.Classify(context.Background(), seam.ClassificationEvidence{
		Phase: seam.PhaseTransport, Outcome: seam.OutcomeFailed, Binding: binding, Cause: dispatchCause(dispatchErr, nil)})
	if !strings.Contains(typed.Message, "is unavailable") {
		t.Fatalf("precondition: classifier should have said unavailable, got %q", typed.Message)
	}
	got := hostSinkFailure(typed, dispatchErr)
	if strings.Contains(got.Message, "is unavailable") || !strings.Contains(got.Message, "frame exceeds bound") {
		t.Fatalf("sink error reported as %q", got.Message)
	}
	if got.UnderlyingCause.Type != "host_sink_error" {
		t.Fatalf("cause: %+v", got.UnderlyingCause)
	}
	if untouched := hostSinkFailure(typed, errors.New("dial tcp: refused")); untouched.Message != typed.Message {
		t.Fatalf("provider transport error was rewritten: %q", untouched.Message)
	}
}
