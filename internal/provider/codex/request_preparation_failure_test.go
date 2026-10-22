package codex

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeRequestPreparationFailureIsNarrowAndOperatorSafe(t *testing.T) {
	for _, cause := range []string{"request_payload_too_large", "request_marshal_failed", "request_identity_unreadable"} {
		got, ok := nativeRequestPreparationFailure(seam.TypedError{
			UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.broker", Type: cause, Message: "raw details are not copied"},
		})
		if !ok || got.Code != seam.CodeProtocolUnqualified || got.Phase != seam.PhaseValidation ||
			got.UnderlyingCause.Source != "provider.codex.request" || got.UnderlyingCause.Type != cause ||
			got.UnderlyingCause.Message != "" || got.Message == "" {
			t.Fatalf("cause %q did not produce safe local preparation failure: %#v, %t", cause, got, ok)
		}
	}
	for _, cause := range []string{"request_shape_invalid", "participant_unavailable", "method_refused"} {
		if _, ok := nativeRequestPreparationFailure(seam.TypedError{
			UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.broker", Type: cause},
		}); ok {
			t.Fatalf("unqualified broker failure %q was converted to a no-effect preparation error", cause)
		}
	}
	if _, ok := nativeRequestPreparationFailure(seam.TypedError{
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.managed-dispatch", Type: "request_payload_too_large"},
	}); ok {
		t.Fatal("same cause from a different boundary was treated as broker preflight")
	}
}
