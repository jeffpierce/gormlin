package credentialauthority

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	historicalCodexRouteType = "RT-OPENAI-SUBSCRIPTION-APPSERVER"
	historicalCodexClass     = "codex-chatgpt-subscription-profile"
)

type HistoricalRecoveryRequest struct {
	Authority        seam.AttemptAuthority
	CredentialSource string
}

type historicalRecoveryState struct {
	source    SourceRecord
	reference storedReference
	grant     storedGrant
}

// Historical recovery selects the saved account/source and exact home, then
// observes its current at-use handle. Old pin/material generations are receipt
// provenance, not eligibility for inspecting the saved native session.
func (a *Authority) ObserveHistoricalRecovery(ctx context.Context, request HistoricalRecoveryRequest) (PreparedBindingView, error) {
	if a == nil {
		return PreparedBindingView{}, validationFailure("authority_missing")
	}
	if err := validateHistoricalRequest(request); err != nil {
		return PreparedBindingView{}, err
	}
	first, adapter, err := a.readHistoricalRecoveryState(ctx, request.Authority)
	if err != nil {
		return PreparedBindingView{}, err
	}
	if err := validateHistoricalState(a, request, first); err != nil {
		return PreparedBindingView{}, err
	}
	observed, err := adapter.Resolve(ctx, first.source)
	defer func() { wipeFingerprintInput(observed.PrivateFingerprintInput) }()
	if err != nil {
		return PreparedBindingView{}, historicalHold(sourceObservationFailure(err))
	}
	if err := validateHistoricalObservation(a, request, first, observed); err != nil {
		return PreparedBindingView{}, err
	}
	qualification := CredentialQualification{ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, HandleKind: HandleProcess}
	handle, _, _, err := wrapHandle(observed.Handle, string(request.Authority.CredentialReferenceID), request.Authority.CredentialGeneration, qualification)
	if err != nil {
		return PreparedBindingView{}, historicalHold("historical_handle_unavailable")
	}
	source, ok := handle.(seam.CredentialSource)
	if !ok || source.SourceIdentity() != request.CredentialSource {
		return PreparedBindingView{}, historicalHold("historical_source_identity_changed")
	}
	second, _, err := a.readHistoricalRecoveryState(ctx, request.Authority)
	if err != nil {
		return PreparedBindingView{}, err
	}
	if !sameHistoricalRecoveryState(first, second) {
		return PreparedBindingView{}, historicalHold("historical_snapshot_changed")
	}
	if err := validateHistoricalState(a, request, second); err != nil {
		return PreparedBindingView{}, err
	}
	return PreparedBindingView{CredentialReference: request.Authority.CredentialReferenceID, CredentialGeneration: request.Authority.CredentialGeneration, ExpectedAuthClass: seam.AuthClassSubscriptionOAuth, Credential: handle}, nil
}

func validateHistoricalRequest(request HistoricalRecoveryRequest) error {
	authority := request.Authority
	binding := authority.Binding
	if authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || !bounded(string(binding.AccountID), maxText) || binding.AccountID != authority.NativeHome.AccountID || binding.RouteTypeID != historicalCodexRouteType || binding.ExecutionMode != seam.ExecutionModeNativeAgent || authority.NativeHome.Validate() != nil || authority.NativeHome.IsZero() || !bounded(request.CredentialSource, maxText) {
		return historicalHold("historical_request_identity_invalid")
	}
	if !bounded(string(binding.RouteInstanceID), maxText) || binding.RouteGeneration <= 0 || !bounded(string(authority.CredentialReferenceID), maxText) {
		return historicalHold("historical_request_coordinates")
	}
	return nil
}

func (a *Authority) readHistoricalRecoveryState(ctx context.Context, authority seam.AttemptAuthority) (historicalRecoveryState, SourceAdapter, error) {
	read, err := a.beginRead(ctx)
	if err != nil {
		return historicalRecoveryState{}, nil, err
	}
	defer read.Close()
	ref, err := readReference(ctx, read, string(authority.CredentialReferenceID))
	if err != nil {
		return historicalRecoveryState{}, nil, historicalHold("historical_reference_unavailable")
	}
	source, err := readSource(ctx, read, ref.SourceID)
	if err != nil {
		return historicalRecoveryState{}, nil, historicalHold("historical_source_unavailable")
	}
	grant, err := readGrant(ctx, read, ref.ReferenceID, string(authority.Binding.RouteInstanceID), string(authority.Binding.ExecutionMode))
	if err != nil {
		return historicalRecoveryState{}, nil, historicalHold("historical_grant_unavailable")
	}
	a.mu.RLock()
	adapter := a.adapters[source.Kind]
	a.mu.RUnlock()
	if adapter == nil {
		return historicalRecoveryState{}, nil, historicalHold("historical_source_adapter_unavailable")
	}
	return historicalRecoveryState{source, ref, grant}, adapter, nil
}

func validateHistoricalState(_ *Authority, request HistoricalRecoveryRequest, state historicalRecoveryState) error {
	authority := request.Authority
	binding := authority.Binding
	if !state.source.Enabled || state.source.Ownership != OwnershipVendorObserver || state.source.SourceID != request.CredentialSource || state.source.AccountID != string(binding.AccountID) || state.reference.ReferenceID != string(authority.CredentialReferenceID) || state.reference.AccountID != string(binding.AccountID) || state.reference.SourceID != state.source.SourceID || !state.reference.Enabled || state.grant.Revision <= 0 || state.grant.RouteInstanceID != string(binding.RouteInstanceID) || state.grant.RouteTypeID != historicalCodexRouteType || state.grant.Mode != binding.ExecutionMode || state.grant.ExpectedCredentialClass != historicalCodexClass {
		return historicalHold("historical_selected_source_identity_changed")
	}
	return nil
}

func validateHistoricalObservation(_ *Authority, _ HistoricalRecoveryRequest, _ historicalRecoveryState, observed ObservedCredential) error {
	if observed.Outcome != seam.CredentialResolved || observed.Handle == nil || observed.EffectiveAuthClass != seam.AuthClassSubscriptionOAuth || observed.Handle.AuthClass() != seam.AuthClassSubscriptionOAuth || observed.MutationOwner != OwnershipVendorObserver {
		return historicalHold("historical_source_unavailable")
	}
	if _, ok := observed.Handle.(seam.CodexProtocolCredential); !ok {
		return historicalHold("historical_codex_capability_missing")
	}
	return nil
}

func sameHistoricalRecoveryState(left, right historicalRecoveryState) bool {
	return left.source == right.source && sameReference(left.reference, right.reference) && left.grant == right.grant
}

func sameReference(left, right storedReference) bool {
	return left.ReferenceID == right.ReferenceID && left.AccountID == right.AccountID &&
		left.SourceID == right.SourceID && left.Enabled == right.Enabled &&
		left.Revision == right.Revision && left.ResolverRevision == right.ResolverRevision &&
		sameGenerationPointer(left.Generation, right.Generation) && left.State == right.State
}

func sameGeneration(left, right generationRow) bool {
	return left.Generation == right.Generation && left.SourceID == right.SourceID &&
		left.SourceRevision == right.SourceRevision && left.ReferenceRevision == right.ReferenceRevision &&
		left.ConfigRevision == right.ConfigRevision && left.FingerprintKeyID == right.FingerprintKeyID &&
		left.Fingerprint == right.Fingerprint && left.ResolverRevision == right.ResolverRevision &&
		left.AuthClass == right.AuthClass && left.Outcome == right.Outcome &&
		sameExpiry(left.ExpiresAt, right.ExpiresAt) && left.PinID == right.PinID && left.PinRevision == right.PinRevision
}

func sameSubjectPin(left, right storedSubjectPin) bool {
	return left.PinID == right.PinID && left.AccountID == right.AccountID &&
		left.Namespace == right.Namespace && left.Subject.Equal(right.Subject) &&
		left.PinRevision == right.PinRevision && left.ConfigRevision == right.ConfigRevision &&
		left.CommandID == right.CommandID
}

func sameExpiry(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func historicalHold(kind string) error {
	return seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential, Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: "The saved Codex source is unavailable (" + kind + ").", UnderlyingCause: seam.UnderlyingCause{Source: "credentialauthority.historical", Type: kind}}
}
