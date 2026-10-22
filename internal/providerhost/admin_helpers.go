package providerhost

import (
	"errors"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"sort"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func emptyTopology() seam.ProviderTopology {
	return seam.ProviderTopology{
		Vendors: []seam.ProviderTopologyVendor{}, Accounts: []seam.ProviderTopologyAccount{},
		BillingLanes: []seam.ProviderTopologyBillingLane{}, Credentials: []seam.ProviderTopologyCredential{},
		Routes: []seam.ProviderTopologyRoute{}, Bindings: []seam.ProviderTopologyBinding{},
		RuntimeBindings: []seam.ProviderTopologyRuntimeBinding{}, Resources: []seam.ProviderTopologyResource{},
		Holds: []seam.ProviderTopologyHold{},
	}
}

func adminError(code seam.Code, cause string) error {
	phase, retry, presentation := seam.PhaseValidation, seam.RetrySafeAfterBackoff, seam.PresentationTransient
	message := "Provider settings are temporarily unavailable (" + cause + ")."
	if code == seam.CodeConfigStale {
		retry, presentation = seam.RetryReconcileFirst, seam.PresentationUserAction
		message = "Configuration changed during this read. Retrying automatically."
	}
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: presentation, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-admin", Type: cause, Message: message}}
}

func runtimeState(configRevision uint64, d providerruntime.Diagnostics) string {
	if d.Closed {
		return seam.TopologyStateClosed
	}
	if d.Held {
		return seam.TopologyStateHeld
	}
	if d.ActiveRevision == 0 {
		return seam.TopologyStateConfigured
	}
	if d.ActiveRevision != configRevision {
		return seam.TopologyStateRevisionMismatch
	}
	return seam.TopologyStateActive
}

func topologyRuntimeBindings(rows []providerruntime.BindingSnapshot) []seam.ProviderTopologyRuntimeBinding {
	out := make([]seam.ProviderTopologyRuntimeBinding, 0, len(rows))
	for _, row := range rows {
		out = append(out, seam.ProviderTopologyRuntimeBinding{
			ModelBindingID: string(row.Binding.ModelBindingID), AccountID: string(row.Binding.AccountID), RouteID: string(row.Binding.RouteInstanceID),
			RouteTypeID: string(row.Binding.RouteTypeID), RouteGeneration: row.Binding.RouteGeneration, VendorModelID: row.Binding.VendorModelID,
			Mode: row.Binding.ExecutionMode, VendorID: row.Metadata.VendorID, AccountLabel: row.Metadata.AccountLabel,
			BillingLaneID: row.Metadata.BillingLaneID, IntendedClass: row.Metadata.IntendedClass,
			ConfiguredAuthSource: row.Metadata.ConfiguredAuthSource, CredentialReferenceID: string(row.CredentialReference),
			CredentialGeneration: row.CredentialGeneration,
			ExpectedAuthClass:    row.ExpectedAuthClass, NativeHome: homeProjection(row.NativeHome), CredentialExpiresAt: row.CredentialExpiresAt,
		})
	}
	return out
}

func homeProjection(home seam.NativeHomeAffinity) seam.NativeHomeProjection {
	return seam.NativeHomeProjection{LayoutVersion: home.LayoutVersion, HomeID: home.HomeID, AccountID: string(home.AccountID), Namespace: home.Namespace}
}

func topologyResources(rows []providerruntime.ResourceDiagnostic) []seam.ProviderTopologyResource {
	out := make([]seam.ProviderTopologyResource, 0, len(rows))
	for _, row := range rows {
		status := row.Status
		switch status {
		case "active", "retiring", "retired", "retirement_failed":
		default:
			status = "unknown"
		}
		out = append(out, seam.ProviderTopologyResource{RouteID: row.RouteInstanceID, Generation: row.Generation,
			CredentialGeneration: row.CredentialGeneration, Status: status, Active: row.Active,
			CandidatePins: row.CandidatePins, LeaseCount: row.LeaseCount, RetirementFailed: status == "retirement_failed"})
	}
	return out
}

func sortTopology(out seam.ProviderTopology) {
	sort.Slice(out.Vendors, func(i, j int) bool { return out.Vendors[i].ID < out.Vendors[j].ID })
	sort.Slice(out.Accounts, func(i, j int) bool { return out.Accounts[i].ID < out.Accounts[j].ID })
	sort.Slice(out.BillingLanes, func(i, j int) bool { return out.BillingLanes[i].ID < out.BillingLanes[j].ID })
	sort.Slice(out.Credentials, func(i, j int) bool { return out.Credentials[i].ID < out.Credentials[j].ID })
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].ID < out.Routes[j].ID })
	sort.Slice(out.Bindings, func(i, j int) bool { return out.Bindings[i].ID < out.Bindings[j].ID })
	sort.Slice(out.RuntimeBindings, func(i, j int) bool {
		return out.RuntimeBindings[i].ModelBindingID < out.RuntimeBindings[j].ModelBindingID
	})
	sort.Slice(out.Holds, func(i, j int) bool { return out.Holds[i].TargetID < out.Holds[j].TargetID })
}

// Retained compatibility name for older mutation callers. Topology has no row
// capacity refusal; actual caller cancellation/memory owns this observation.
func tooManyTopologyRows(_ providerconfig.Desired) bool { return false }

func metadataHoldCause(err error) string {
	var value seam.TypedError
	if errors.As(err, &value) {
		return sanitizeCause(value.UnderlyingCause.Type)
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil {
		return sanitizeCause(pointer.UnderlyingCause.Type)
	}
	return startupCause(err)
}
