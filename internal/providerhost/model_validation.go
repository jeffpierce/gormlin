package providerhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func modelText(value string) bool {
	return len(value) <= 256 && strings.TrimSpace(value) != "" && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validModelRequest(r seam.ProviderModelAdd, endpoint seam.SurfaceEndpoint) bool {
	b := r.BaseBinding
	for _, value := range []string{string(r.CommandID), r.CredentialReferenceID, r.BillingLaneID, r.ModelBindingID, r.VendorModelID, r.Label,
		string(b.ModelBindingID), string(b.AccountID), string(b.RouteInstanceID), string(b.RouteTypeID), b.VendorModelID,
		string(endpoint.EndpointID), string(endpoint.PrincipalID), string(endpoint.HostID)} {
		if !modelText(value) {
			return false
		}
	}
	return endpoint.Generation > 0 && r.ExpectedRevision > 0 && r.ExpectedRevision < math.MaxInt64 && b.RouteGeneration > 0 && b.ExecutionMode.Valid() &&
		((r.SelectionSource == "manual" && r.ObservationID == "") || (r.SelectionSource == "discovered" && modelText(r.ObservationID)))
}

func modelRequestDigest(r seam.ProviderModelAdd, principal seam.OpaqueID) string {
	encoded, _ := json.Marshal(struct {
		Operation string
		Request   seam.ProviderModelAdd
		Principal seam.OpaqueID
	}{"add", r, principal})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func legacyModelRequestDigest(r seam.ProviderModelAdd, principal seam.OpaqueID) string {
	encoded, _ := json.Marshal(struct {
		Request   seam.ProviderModelAdd
		Principal seam.OpaqueID
	}{r, principal})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func modelBaseMatches(topology seam.ProviderTopology, r seam.ProviderModelAdd) bool {
	b := r.BaseBinding
	for _, row := range topology.Bindings {
		if row.ID == string(b.ModelBindingID) && row.Status == seam.TopologyBindingActivated && row.Enabled &&
			row.AccountID == string(b.AccountID) && row.RouteID == string(b.RouteInstanceID) && row.RouteTypeID == string(b.RouteTypeID) &&
			row.RouteGeneration == b.RouteGeneration && row.VendorModelID == b.VendorModelID && row.Mode == b.ExecutionMode &&
			row.CredentialReferenceID == r.CredentialReferenceID && row.BillingLaneID == r.BillingLaneID {
			return true
		}
	}
	return false
}

func (a *ModelAdmin) validateModelSelection(ctx context.Context, r seam.ProviderModelAdd) error {
	if r.SelectionSource == "manual" {
		return nil
	}
	if a.resources.ModelDiscovery == nil {
		return modelError(seam.CodeRouteUnavailable, "model_inventory_unavailable")
	}
	snapshot, err := a.resources.ModelDiscovery.Read(ctx, r.BaseBinding)
	if err != nil || !snapshot.Current || snapshot.Stale || snapshot.Refreshing || snapshot.ObservedConfigurationRevision != r.ExpectedRevision || snapshot.LastSuccess == nil || string(snapshot.LastSuccess.ID) != r.ObservationID {
		return modelError(seam.CodeConfigStale, "model_inventory_changed")
	}
	for _, row := range snapshot.LastSuccess.Models {
		if row.ID == r.VendorModelID {
			return nil
		}
	}
	return modelError(seam.CodeConfigConflict, "model_not_available_in_inventory")
}

func modelError(code seam.Code, cause string) error {
	message := "Model binding change was not confirmed. Retain this request and retry the same command; read provider settings before starting a different change."
	refusal := seam.RefusalUnclassified
	switch code {
	case seam.CodeConfigStale, seam.CodeCommitConflict:
		refusal = seam.RefusalRevisionConflict
	case seam.CodeConfigConflict:
		refusal = seam.RefusalPolicyHold
	case seam.CodeProtocolUnqualified:
		refusal = seam.RefusalMalformedRequest
	case seam.CodeRouteUnavailable:
		refusal = seam.RefusalDependencyUnavailable
	case seam.CodeCancelled:
		refusal = seam.RefusalCancelled
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseReconciliation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, CauseType: refusal, UnderlyingCause: seam.UnderlyingCause{Source: "provider-model-admin", Type: cause, Message: message}}
}
