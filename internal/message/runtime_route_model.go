package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) selectRouteModelProvider(ctx context.Context, revision seam.ConfigRevision, cmd seam.SendCommand) (seam.BindingCoordinate, providerSnapshot, *seam.RouteModelCoordinate, *seam.TypedError) {
	if failure := a.validateConversation(ctx, cmd); failure != nil {
		return seam.BindingCoordinate{}, providerSnapshot{}, nil, failure
	}
	if cmd.RouteModel == nil || cmd.ModelBindingID != "" || cmd.ExpectedBinding != nil ||
		cmd.ExecutionMode != cmd.RouteModel.ExecutionMode || !selectedRouteModelValid(*cmd.RouteModel) {
		return routeModelRefusal("route_choice_conflicts_with_legacy_binding")
	}
	if a.runtime == nil || a.readRouteModelChoice == nil {
		return routeModelRefusal("route_model_authority_unavailable")
	}
	choice, metadata, failure := a.readRouteModelChoice(ctx, revision, *cmd.RouteModel)
	if failure != nil {
		return seam.BindingCoordinate{}, providerSnapshot{}, nil, failure
	}
	if !sameSelectedRouteModel(choice.RouteModelIntent, *cmd.RouteModel) ||
		!choice.ProvenanceValid() || metadata.BillingLaneID != string(choice.BillingLaneID) {
		return routeModelRefusal("route_model_authority_mismatch")
	}
	numeric := choice.ConfigurationRevision
	if numeric == 0 {
		return routeModelRefusal("route_model_revision_mismatch")
	}
	lease, err := a.runtime.AcquireRoute(ctx, numeric,
		providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration},
		choice.AccountID, choice.RouteTypeID, choice.CredentialReference)
	if err != nil {
		cause := "route_lease_unavailable"
		var runtimeErr *providerruntime.Error
		if errors.As(err, &runtimeErr) {
			cause = runtimeErr.Code
		}
		typed := runtimeAdmissionFailure(cause, runtimeErr)
		return seam.BindingCoordinate{}, providerSnapshot{}, nil, &typed
	}
	snapshot := lease.Snapshot()
	handle := lease.Credential()
	if handle == nil || handle.ReferenceID() != choice.CredentialReference ||
		handle.Generation() != snapshot.CredentialGeneration {
		_ = lease.Release(context.Background())
		return routeModelRefusal("route_credential_unavailable")
	}
	choice = routeModelWithLeasedCredential(choice, snapshot.CredentialGeneration)
	if !choice.RouteModelIntent.Complete() {
		_ = lease.Release(context.Background())
		return routeModelRefusal("route_model_current_coordinate_incomplete")
	}
	binding := choice.BindingProjection()
	adapter, err := lease.AdapterForModel(binding)
	if err != nil || adapter == nil || adapter.BindingID() != "" {
		_ = lease.Release(context.Background())
		return routeModelRefusal("route_model_adapter_unavailable")
	}
	provider := providerSnapshot{adapter: adapter, credential: handle,
		resolver: pinnedCredentialResolver{handle: handle, expiresAt: snapshot.CredentialExpiresAt},
		metadata: metadata, hasMetadata: true,
		releaseLease: func() { _ = lease.Release(context.Background()) }}
	if cmd.ExecutionMode == seam.ExecutionModeNativeAgent {
		native, ok := adapter.(seam.NativeHomeProvider)
		if !ok || native.NativeHomeAffinity().Validate() != nil || native.NativeHomeAffinity().AccountID != choice.AccountID {
			_ = lease.Release(context.Background())
			return routeModelRefusal("route_model_native_home_unavailable")
		}
		provider.nativeHome = native.NativeHomeAffinity()
	}
	return binding, provider, seam.CloneRouteModelCoordinate(&choice), nil
}

// routeModelWithLeasedCredential applies the lease's current credential
// coordinate without treating an older inventory observation as eligibility.
// Callers still validate that the lease belongs to the exact selected route.
func routeModelWithLeasedCredential(choice seam.RouteModelCoordinate, generation int64) seam.RouteModelCoordinate {
	if choice.CredentialGeneration != generation {
		choice.ObservationID = ""
		choice.ObservationAt = time.Time{}
		choice.ObservationProvenance = seam.RouteModelObservationUnavailable
		choice.Capabilities = nil
	}
	choice.CredentialGeneration = generation
	return choice
}

func selectedRouteModelValid(choice seam.RouteModelIntent) bool {
	return choice.AccountID != "" && choice.RouteInstanceID != "" && choice.RouteTypeID != "" &&
		choice.BillingLaneID != "" && choice.VendorModelID != "" && choice.ExecutionMode.Valid()
}

// Only the operator's explicit selection is stable across a configuration or
// credential refresh. Route and credential generations are resolved at send.
func sameSelectedRouteModel(current, selected seam.RouteModelIntent) bool {
	return seam.SameRouteModelSelection(current, selected)
}

func routeModelRefusal(cause string) (seam.BindingCoordinate, providerSnapshot, *seam.RouteModelCoordinate, *seam.TypedError) {
	code := seam.CodeConfigStale
	message := "The selected account or provider route no longer matches the current settings."
	if cause == "route_model_native_home_unavailable" || cause == "route_model_authority_unavailable" || cause == "route_model_adapter_unavailable" {
		code = seam.CodePolicyUnavailable
	}
	switch cause {
	case "route_model_authority_unavailable":
		message = "The provider route service is unavailable."
	case "route_credential_unavailable":
		message = "The selected account's current credential is unavailable."
	case "route_model_adapter_unavailable":
		message = "The selected route has no working provider adapter."
	case "route_model_native_home_unavailable":
		message = "The selected native provider route is unavailable."
	case "route_choice_conflicts_with_legacy_binding", "route_model_current_coordinate_incomplete":
		message = "The selected account, route, and model did not form a complete request."
	}
	return seam.BindingCoordinate{}, providerSnapshot{}, nil, &seam.TypedError{Code: code,
		Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation:    seam.PresentationUserAction,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "message.route_model", Type: cause}}
}

func routeModelObservationID(choice *seam.RouteModelCoordinate) seam.OpaqueID {
	if choice == nil {
		return ""
	}
	return choice.ObservationID
}

func routeModelIfDispatched(choice *seam.RouteModelCoordinate, actual *seam.BindingCoordinate) *seam.RouteModelCoordinate {
	if actual == nil {
		return nil
	}
	return seam.CloneRouteModelCoordinate(choice)
}
