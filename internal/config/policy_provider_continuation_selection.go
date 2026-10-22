package config

import (
	"bytes"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func qualifyContinuationSelection(oldConfig, currentConfig Config, accepted seam.Accepted, actual seam.UsageAttribution, currentRevision seam.ConfigRevision, nativeHome seam.NativeHomeAffinity) error {
	expected := accepted.ProviderSnapshot
	if expected.CredentialReferenceID == "" || expected.CredentialGeneration <= 0 || actual.CredentialReferenceID != expected.CredentialReferenceID || actual.CredentialGeneration <= 0 {
		return continuationProviderError("policy_provider_continuation_credential_unqualified", "The resumed request does not retain the accepted credential reference.")
	}
	if expected.EffectiveAuthClass != "" && (actual.EffectiveAuthSource == nil || *actual.EffectiveAuthSource != string(expected.EffectiveAuthClass)) {
		return continuationProviderError("policy_provider_continuation_auth_class_changed", "The resumed request changed the accepted credential authentication class.")
	}
	if !sameContinuationSelection(accepted.SelectedBinding, accepted.SelectedRouteModel, actual.SelectedBinding, actual.SelectedRouteModel, expected.CredentialReferenceID) {
		return continuationProviderError("policy_provider_continuation_selection_changed", "The resumed request selected a different provider lane or model.")
	}
	mode := actual.SelectedBinding.ExecutionMode
	if mode == seam.ExecutionModeNativeAgent {
		if expected.NativeHome.Validate() != nil || nativeHome.Validate() != nil || expected.NativeHome != nativeHome {
			return continuationProviderError("policy_provider_continuation_native_home_changed", "The resumed native request no longer belongs to its accepted account home.")
		}
	}
	oldView := actual
	oldView.RequestedBinding = accepted.SelectedBinding
	oldView.SelectedBinding = accepted.SelectedBinding
	oldView.SelectedRouteModel = seam.CloneRouteModelCoordinate(accepted.SelectedRouteModel)
	oldView.Metadata = expected.Metadata
	oldView.CredentialReferenceID = expected.CredentialReferenceID
	oldView.CredentialGeneration = expected.CredentialGeneration
	oldView.ConfigRevision = accepted.ConfigRevision
	if err := ValidateUsageBinding(oldConfig, oldView); err != nil {
		return continuationProviderError("policy_provider_continuation_accepted_selection_invalid", "The accepted provider selection no longer qualifies against its retained snapshot.")
	}
	currentView := actual
	currentView.RequestedBinding = actual.SelectedBinding
	currentView.SelectedRouteModel = seam.CloneRouteModelCoordinate(actual.SelectedRouteModel)
	currentView.ConfigRevision = currentRevision
	if err := ValidateUsageBinding(currentConfig, currentView); err != nil {
		return continuationProviderError("policy_provider_continuation_current_selection_invalid", "The resumed provider selection does not qualify against current configuration.")
	}
	oldMetadata, err := continuationMetadata(oldConfig, accepted.SelectedBinding, accepted.SelectedRouteModel)
	if err != nil || !sameContinuationMetadata(oldMetadata, expected.Metadata) {
		return continuationProviderError("policy_provider_continuation_accepted_metadata_invalid", "The accepted provider attribution does not match its retained snapshot.")
	}
	currentMetadata, err := continuationMetadata(currentConfig, actual.SelectedBinding, actual.SelectedRouteModel)
	if err != nil || !sameContinuationMetadata(currentMetadata, actual.Metadata) || !sameContinuationMetadata(oldMetadata, currentMetadata) {
		return continuationProviderError("policy_provider_continuation_lane_changed", "The resumed request changed its provider, payer, billing class, or authentication lane.")
	}
	if (oldConfig.Providers == nil) != (currentConfig.Providers == nil) {
		return continuationProviderError("policy_provider_continuation_provider_graph_unqualified", "The accepted and current provider route representations cannot be compared.")
	}
	if oldConfig.Providers != nil {
		if err = sameProviderRouteDestination(oldConfig, currentConfig, accepted.SelectedBinding, actual.SelectedBinding, expected.CredentialReferenceID); err != nil {
			return err
		}
	}
	return nil
}

func sameContinuationSelection(oldBinding seam.BindingCoordinate, oldRoute *seam.RouteModelCoordinate, actualBinding seam.BindingCoordinate, actualRoute *seam.RouteModelCoordinate, credential seam.CredentialReferenceID) bool {
	if !sameStableBinding(oldBinding, actualBinding) {
		return false
	}
	if (oldRoute == nil) != (actualRoute == nil) {
		return false
	}
	if oldRoute == nil {
		return true
	}
	return oldRoute.BindingProjection() == oldBinding && actualRoute.BindingProjection() == actualBinding &&
		seam.SameRouteModelSelection(oldRoute.RouteModelIntent, actualRoute.RouteModelIntent) &&
		oldRoute.CredentialReference == credential && actualRoute.CredentialReference == credential
}

func sameStableBinding(a, b seam.BindingCoordinate) bool {
	return a.ModelBindingID == b.ModelBindingID && a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode
}

func continuationMetadata(c Config, binding seam.BindingCoordinate, route *seam.RouteModelCoordinate) (seam.UsageBindingMetadata, error) {
	if route != nil {
		return RouteModelMetadata(c, route.RouteModelIntent)
	}
	return BindingMetadata(c, binding)
}

func sameContinuationMetadata(a, b seam.UsageBindingMetadata) bool {
	return a.VendorID != "" && a.VendorID == b.VendorID && a.BillingLaneID != "" && a.BillingLaneID == b.BillingLaneID &&
		a.IntendedClass != "" && a.IntendedClass == b.IntendedClass &&
		a.ConfiguredAuthSource != "" && a.ConfiguredAuthSource == b.ConfiguredAuthSource
}

func sameProviderRouteDestination(oldConfig, currentConfig Config, oldBinding, currentBinding seam.BindingCoordinate, reference seam.CredentialReferenceID) error {
	oldRoute, oldCredential, oldDescriptor, err := continuationProviderRoute(oldConfig, oldBinding, reference)
	if err != nil {
		return continuationProviderError("policy_provider_continuation_accepted_route_unavailable", "The accepted provider route identity cannot be qualified.")
	}
	currentRoute, currentCredential, currentDescriptor, err := continuationProviderRoute(currentConfig, currentBinding, reference)
	if err != nil {
		return continuationProviderError("policy_provider_continuation_current_route_unavailable", "The current provider route identity cannot be qualified.")
	}
	if oldCredential.SourceID == "" || oldCredential.SourceID != currentCredential.SourceID || oldDescriptor.ID != currentDescriptor.ID || oldDescriptor.Settings != currentDescriptor.Settings {
		return continuationProviderError("policy_provider_continuation_credential_source_changed", "The resumed request changed its provider credential source or route contract.")
	}
	switch oldDescriptor.Settings {
	case providerconfig.SettingsHTTP, providerconfig.SettingsCustom:
		oldJSON, oldErr := canonicalProviderSettings(oldRoute.Settings)
		newJSON, newErr := canonicalProviderSettings(currentRoute.Settings)
		if oldErr != nil || newErr != nil || !bytes.Equal(oldJSON, newJSON) {
			return continuationProviderError("policy_provider_continuation_destination_changed", "The resumed request changed its configured provider destination.")
		}
	case providerconfig.SettingsProcess:
		var oldSettings, newSettings providerconfig.ProcessSettings
		if json.Unmarshal(oldRoute.Settings, &oldSettings) != nil || json.Unmarshal(currentRoute.Settings, &newSettings) != nil ||
			oldSettings.ProtocolContractID != newSettings.ProtocolContractID {
			return continuationProviderError("policy_provider_continuation_protocol_changed", "The resumed native route changed its provider protocol contract.")
		}
	default:
		return continuationProviderError("policy_provider_continuation_settings_unqualified", "The resumed provider route settings cannot be compared safely.")
	}
	return nil
}

func continuationProviderRoute(c Config, binding seam.BindingCoordinate, reference seam.CredentialReferenceID) (providerconfig.Route, providerconfig.CredentialReference, providerconfig.RouteTypeDescriptor, error) {
	if c.Providers == nil || reference == "" {
		return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
	}
	desired := c.Providers.Desired
	var route *providerconfig.Route
	for i := range desired.Routes {
		if desired.Routes[i].ID == string(binding.RouteInstanceID) {
			if route != nil {
				return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
			}
			route = &desired.Routes[i]
		}
	}
	if route == nil || route.AccountID != string(binding.AccountID) || route.TypeID != string(binding.RouteTypeID) || route.CredentialID != string(reference) {
		return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
	}
	var credential *providerconfig.CredentialReference
	for i := range desired.Credentials {
		if desired.Credentials[i].ID == route.CredentialID {
			if credential != nil {
				return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
			}
			credential = &desired.Credentials[i]
		}
	}
	if credential == nil || credential.AccountID != route.AccountID || !credential.Enabled {
		return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
	}
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(route.TypeID)
	if !ok || descriptor.ID != route.TypeID {
		return providerconfig.Route{}, providerconfig.CredentialReference{}, providerconfig.RouteTypeDescriptor{}, errContinuationRoute
	}
	return *route, *credential, descriptor, nil
}

var errContinuationRoute = continuationRouteError{}

type continuationRouteError struct{}

func (continuationRouteError) Error() string { return "provider route is not uniquely qualified" }

func canonicalProviderSettings(raw json.RawMessage) ([]byte, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
