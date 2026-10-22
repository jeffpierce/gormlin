package provideractivation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type expectedProviderBinding struct {
	coordinate      seam.BindingCoordinate
	metadata        seam.UsageBindingMetadata
	reference       seam.CredentialReferenceID
	credentialClass string
}

// ValidateProviderCandidate compares a prepared runtime candidate and its
// credential observations with one immutable desired configuration snapshot. It
// performs no publication, persistence, provider work, or capability probing.
func ValidateProviderCandidate(next config.Snapshot, candidate *providerruntime.Candidate, prepared []*credentialauthority.PreparedCredential, excluded map[string]providerruntime.RouteUnavailable) error {
	if next.Revision == 0 {
		return failure("config_revision_missing")
	}
	if candidate == nil {
		return failure("runtime_candidate_missing")
	}
	if next.Config.Providers == nil {
		return failure("normalized_provider_state_required")
	}
	snapshot := candidate.Snapshot()
	if snapshot.Revision != next.Revision {
		return failure("runtime_candidate_revision_mismatch")
	}
	desired := runtimeProviderExpectation(next.Config.Providers.Desired, excluded)
	projection, err := config.CompileProviderProjection(desired, next.Config.Providers.RouteGenerations)
	if err != nil {
		return failure("provider_projection_invalid")
	}
	expected, err := expectedBindings(desired, projection)
	if err != nil {
		return failure(err.Error())
	}
	if err := compareCandidate(snapshot.Bindings, expected); err != nil {
		return failure(err.Error())
	}
	if err := comparePrepared(next.Revision, next.Config.Providers.Desired, desired, snapshot.Bindings, expected, prepared); err != nil {
		return failure(err.Error())
	}
	if err := compareCandidateRoutes(next, snapshot, desired, prepared, excluded); err != nil {
		return failure(err.Error())
	}
	return nil
}

func expectedBindings(desired providerconfig.Desired, projection config.ProviderProjection) (map[seam.OpaqueID]expectedProviderBinding, error) {
	routes := make(map[string]providerconfig.Route, len(desired.Routes))
	credentials := make(map[string]providerconfig.CredentialReference, len(desired.Credentials))
	for _, route := range desired.Routes {
		routes[route.ID] = route
	}
	for _, credential := range desired.Credentials {
		credentials[credential.ID] = credential
	}
	expected := make(map[seam.OpaqueID]expectedProviderBinding, len(projection.Bindings))
	for _, row := range projection.Bindings {
		id := row.Coordinate.ModelBindingID
		if _, duplicate := expected[id]; duplicate {
			return nil, errorString("projection_binding_duplicate")
		}
		route, routeOK := routes[string(row.Coordinate.RouteInstanceID)]
		credential, credentialOK := credentials[route.CredentialID]
		if !routeOK || !credentialOK || credential.AccountID != string(row.Coordinate.AccountID) {
			return nil, errorString("projection_credential_identity")
		}
		authClass, ok := credentialClass(credential, route.ID, row.Coordinate.ExecutionMode)
		if !ok {
			return nil, errorString("projection_credential_grant")
		}
		metadata, ok := projection.Metadata[id]
		if !ok || metadata.ConfiguredAuthSource == "" || metadata.ConfiguredAuthSource != string(authClass) {
			return nil, errorString("projection_credential_class")
		}
		expected[id] = expectedProviderBinding{coordinate: row.Coordinate, metadata: metadata, reference: seam.CredentialReferenceID(credential.ID), credentialClass: authClass}
	}
	return expected, nil
}

func credentialClass(reference providerconfig.CredentialReference, routeID string, mode seam.ExecutionMode) (string, bool) {
	var class string
	for _, use := range reference.Uses {
		if use.RouteID != routeID {
			continue
		}
		for _, allowed := range use.Modes {
			if allowed != mode {
				continue
			}
			if class != "" && class != use.ExpectedCredentialClass {
				return "", false
			}
			class = use.ExpectedCredentialClass
		}
	}
	if class == "" {
		return "", false
	}
	return class, true
}

func compareCandidate(actual []providerruntime.BindingSnapshot, expected map[seam.OpaqueID]expectedProviderBinding) error {
	if len(actual) != len(expected) {
		return errorString("runtime_binding_set_mismatch")
	}
	seen := make(map[seam.OpaqueID]struct{}, len(actual))
	for _, binding := range actual {
		id := binding.Binding.ModelBindingID
		expectedBinding, ok := expected[id]
		if !ok {
			return errorString("runtime_binding_unexpected")
		}
		if _, duplicate := seen[id]; duplicate {
			return errorString("runtime_binding_duplicate")
		}
		seen[id] = struct{}{}
		if !isZeroNativeHome(binding.NativeHome) && binding.NativeHome.Validate() != nil {
			return errorString("runtime_native_home_malformed")
		}
		if binding.Binding != expectedBinding.coordinate || binding.Metadata != expectedBinding.metadata ||
			binding.CredentialReference != expectedBinding.reference || binding.CredentialGeneration <= 0 {
			return errorString("runtime_binding_identity_mismatch")
		}
	}
	return nil
}

func desiredCredential(desired providerconfig.Desired, reference seam.CredentialReferenceID) (providerconfig.CredentialReference, bool) {
	for _, candidate := range desired.Credentials {
		if candidate.ID == string(reference) {
			return candidate, true
		}
	}
	return providerconfig.CredentialReference{}, false
}

func sameExpiry(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

type validationReason string

func (e validationReason) Error() string { return string(e) }
func errorString(value string) error     { return validationReason(value) }
