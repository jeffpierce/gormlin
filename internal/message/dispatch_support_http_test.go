package message

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type observedHTTPError int

func (e observedHTTPError) Error() string { return "provider HTTP rejection" }
func (e observedHTTPError) Status() int   { return int(e) }

func TestObservedHTTPRejectionDoesNotBecomeLostStream(t *testing.T) {
	outcome, phase := classifyTerminal("", errors.Join(errors.New("adapter wrapper"), observedHTTPError(400)), nil)
	if outcome != seam.OutcomeFailed || phase != seam.PhaseProvider {
		t.Fatalf("observed HTTP 400: %s/%s", outcome, phase)
	}
	outcome, phase = classifyTerminal("", errors.New("stream ended without a terminal"), nil)
	if outcome != seam.OutcomeInterrupted || phase != seam.PhaseStream {
		t.Fatalf("unframed stream: %s/%s", outcome, phase)
	}
}

func TestAdapterPreflightNoEffectIsFailedNotLostStream(t *testing.T) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	result, phase := classifyDispatchTerminal(out, errors.New("request encoding refused"), nil, false)
	if result != seam.OutcomeFailed || phase != seam.PhaseValidation {
		t.Fatalf("local preflight classified as %s/%s", result, phase)
	}
	typed := preflightDispatchFailure(errors.New("encoding failed"), &seam.UnderlyingCause{Source: "provider", Type: "encoding_failed"})
	if typed.Code != seam.CodeProtocolUnqualified || wireOutcomeFor(typed.Code) != seam.OutcomeFailed {
		t.Fatalf("local preflight wire outcome: %+v", typed)
	}
	credential := seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Message:         "Selected credential unavailable. No provider request was sent.",
		UnderlyingCause: seam.UnderlyingCause{Source: "credentialauthority", Type: "credential_absent"}}
	preserved := preflightDispatchFailure(credential, dispatchCause(credential, nil))
	if preserved.Code != credential.Code || preserved.Phase != credential.Phase || preserved.Message != credential.Message ||
		wireOutcomeFor(preserved.Code) != seam.OutcomeFailed {
		t.Fatalf("typed local credential failure became ambiguous: %+v", preserved)
	}
	result, phase = classifyDispatchTerminal(out, errors.New("effect uncertain"), nil, true)
	if result != seam.OutcomeInterrupted || phase != seam.PhaseStream {
		t.Fatalf("possible effect lost uncertainty: %s/%s", result, phase)
	}
}
