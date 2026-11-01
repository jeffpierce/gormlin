package codex

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (i *RecoveryInspector) ReadCompleted(ctx context.Context, attempt seam.SavedProviderAttempt, credential seam.CredentialHandle) seam.RecoveredProviderResponse {
	out := seam.RecoveredProviderResponse{Unsupported: []string{}}
	o := seam.RecoveryObservation{
		ThreadID: attempt.Session.ProviderSessionID, TurnID: attempt.Session.ProviderTurnID, State: "unavailable",
	}
	out.Observation = o
	if isCapturedProtocolCredential(credential) {
		out.Reason = capturedTransportRequired
		return out
	}
	source, sourceOK := credential.(seam.CredentialSource)
	proc, processOK := credential.(seam.ProcessCredentialHandle)
	if !sourceOK || !processOK || source.SourceIdentity() == "" ||
		source.SourceIdentity() != attempt.Decision.CredentialSource || o.ThreadID == "" || o.TurnID == "" {
		out.Reason = "saved_profile_or_turn_unqualified"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	transport := i.factory()
	if transport == nil {
		out.Reason = "provider_preview_unavailable"
		return out
	}
	if err := transport.Dial(ctx, proc.Env()); err != nil {
		out.Reason = "provider_preview_unavailable"
		return out
	}
	defer transport.Close()
	o.CredentialSource = source.SourceIdentity()
	returnResult := readCompletedConnected(ctx, i, transport, o)
	return returnResult
}
