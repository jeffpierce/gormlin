package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BindingMetadata resolves attribution from the same configuration snapshot as
// the exact binding coordinate. Policy and usage share this join so an account,
// route, or billing lane cannot be independently selected by those consumers.
// This legacy catalog branch remains until the desired-state activation join
// supplies revision-owned provider entities. It grants no runtime readiness.
func BindingMetadata(c Config, coordinate seam.BindingCoordinate) (seam.UsageBindingMetadata, error) {
	if c.Providers != nil {
		return providerStateBindingMetadata(c, coordinate)
	}
	found := false
	for _, binding := range c.Bindings {
		if binding.Coordinate.ModelBindingID != coordinate.ModelBindingID {
			continue
		}
		if found || binding.Coordinate != coordinate {
			return seam.UsageBindingMetadata{}, fmt.Errorf("binding coordinate is ambiguous or differs from the configuration snapshot")
		}
		found = true
	}
	if !found {
		return seam.UsageBindingMetadata{}, fmt.Errorf("binding is absent from the configuration snapshot")
	}
	account, err := catalog.AccountByID(string(coordinate.AccountID))
	if err != nil {
		return seam.UsageBindingMetadata{}, err
	}
	route, err := catalog.RouteInstanceByID(string(coordinate.RouteInstanceID))
	if err != nil {
		return seam.UsageBindingMetadata{}, err
	}
	routeType, err := catalog.RouteTypeByID(string(coordinate.RouteTypeID))
	if err != nil {
		return seam.UsageBindingMetadata{}, err
	}
	if route.AccountID != string(coordinate.AccountID) ||
		route.ModelBindingID != string(coordinate.ModelBindingID) ||
		route.RouteTypeID != string(coordinate.RouteTypeID) ||
		route.RouteGeneration != coordinate.RouteGeneration ||
		account.SelectedModelBindingID != string(coordinate.ModelBindingID) ||
		account.SelectedRouteTypeID != string(coordinate.RouteTypeID) ||
		routeType.VendorID != account.VendorID ||
		!routeType.Allows(coordinate.ExecutionMode) ||
		account.RequiredMode != coordinate.ExecutionMode ||
		account.BillingLaneID == "" || routeType.IntendedBillingLane != account.IntendedLane {
		return seam.UsageBindingMetadata{}, fmt.Errorf("configured binding, account, route and billing lane do not agree")
	}
	return seam.UsageBindingMetadata{
		VendorID: account.VendorID, AccountLabel: account.OperatorLabel,
		BillingLaneID: account.BillingLaneID, IntendedClass: account.IntendedLane,
		ConfiguredAuthSource: routeType.CredentialClass,
	}, nil
}

func providerStateBindingMetadata(c Config, coordinate seam.BindingCoordinate) (seam.UsageBindingMetadata, error) {
	_, projection, err := providerProjection(c)
	if err != nil {
		return seam.UsageBindingMetadata{}, err
	}
	return projectionMetadata(projection, coordinate)
}

func projectionMetadata(projection ProviderProjection, coordinate seam.BindingCoordinate) (seam.UsageBindingMetadata, error) {
	found := false
	for _, candidate := range projection.Bindings {
		if candidate.Coordinate.ModelBindingID != coordinate.ModelBindingID {
			continue
		}
		if found || candidate.Coordinate != coordinate {
			return seam.UsageBindingMetadata{}, fmt.Errorf("provider binding coordinate is ambiguous or differs from the desired projection")
		}
		found = true
	}
	if !found {
		return seam.UsageBindingMetadata{}, fmt.Errorf("provider binding is absent from the desired projection")
	}
	metadata, ok := projection.Metadata[coordinate.ModelBindingID]
	if !ok {
		return seam.UsageBindingMetadata{}, fmt.Errorf("provider binding metadata is absent from the desired projection")
	}
	return metadata, nil
}

// ValidateUsageBinding checks the actual attempted attribution against its
// accepted revision. Historical snapshots stay authoritative after later edits.
func ValidateUsageBinding(c Config, attribution seam.UsageAttribution) error {
	if route := attribution.SelectedRouteModel; route != nil {
		if attribution.SelectedBinding != route.BindingProjection() ||
			attribution.RequestedBinding != route.BindingProjection() ||
			attribution.ConfigRevision.String() != fmt.Sprint(route.ConfigurationRevision) ||
			attribution.CredentialReferenceID != route.CredentialReference ||
			attribution.CredentialGeneration != route.CredentialGeneration {
			return fmt.Errorf("route model attribution differs from accepted coordinate")
		}
		metadata, err := RouteModelMetadata(c, route.RouteModelIntent)
		if err != nil {
			return err
		}
		// The request's class can differ from its lane's by the request-class
		// rule (RouteModelRequestMetadata), never otherwise.
		if metadata.BillingLaneID != attribution.Metadata.BillingLaneID || metadata.VendorID != attribution.Metadata.VendorID ||
			!requestClassAgrees(c, string(route.RouteInstanceID), metadata.IntendedClass, attribution.Metadata.IntendedClass) {
			return fmt.Errorf("route model payer attribution differs from configuration")
		}
		return nil
	}
	metadata, err := BindingMetadata(c, attribution.SelectedBinding)
	if err != nil {
		return err
	}
	for _, binding := range c.Bindings {
		if binding.Coordinate == attribution.SelectedBinding &&
			(binding.ModelSelectionHold || binding.Coordinate.VendorModelID == "") {
			return fmt.Errorf("selected binding has no qualified model selection")
		}
	}
	// Request-policy scope is the binding-owned lane and class. Display labels
	// and optional transport evidence are not policy identity coordinates.
	if metadata.BillingLaneID != attribution.Metadata.BillingLaneID ||
		metadata.IntendedClass != attribution.Metadata.IntendedClass {
		return fmt.Errorf("attempt attribution differs from the accepted configuration snapshot")
	}
	return nil
}
