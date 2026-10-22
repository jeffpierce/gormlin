package config

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func exactSelectedTuple(actual, expected catalog.ModelBinding) error {
	a, e := actual.Coordinate, expected.Coordinate
	if actual.SelectionOrder != expected.SelectionOrder || a.AccountID != e.AccountID || a.RouteInstanceID != e.RouteInstanceID || a.RouteTypeID != e.RouteTypeID || a.ModelBindingID != e.ModelBindingID || a.VendorModelID != e.VendorModelID || a.ExecutionMode != e.ExecutionMode {
		return &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: string(a.ModelBindingID), Reason: "durable selected binding tuple differs from the authoritative catalog", Hold: true}
	}
	return nil
}

func importSettings(binding catalog.ModelBinding, descriptor providerconfig.RouteTypeDescriptor, options ProviderImportOptions) (json.RawMessage, error) {
	switch binding.SelectionOrder {
	case catalog.SelectionFirst:
		if descriptor.Settings != providerconfig.SettingsHTTP {
			return nil, fmt.Errorf("first selected route is not an HTTP settings descriptor")
		}
		return json.Marshal(importHTTPSettings{SchemaVersion: providerconfig.SchemaVersion, BaseURL: "https://api.anthropic.com"})
	case catalog.SelectionFastFollow:
		if descriptor.Settings != providerconfig.SettingsProcess {
			return nil, fmt.Errorf("fast-follow selected route is not a process settings descriptor")
		}
		installation := providerconfig.CodexInstallationForPath(options.CodexExecutable)
		return json.Marshal(providerconfig.ProcessSettings{SchemaVersion: providerconfig.SchemaVersion, Installation: &installation})
	default:
		return nil, fmt.Errorf("legacy selection order %q is unsupported", binding.SelectionOrder)
	}
}

func addLane(lanes map[string]providerconfig.BillingLane, account catalog.Account, route catalog.RouteType) error {
	if old, ok := lanes[account.BillingLaneID]; ok && old.IntendedClass != route.IntendedBillingLane {
		return fmt.Errorf("provider import: billing lane %q has conflicting catalog classes", account.BillingLaneID)
	}
	lanes[account.BillingLaneID] = providerconfig.BillingLane{ID: account.BillingLaneID, Label: account.IntendedLane, IntendedClass: route.IntendedBillingLane}
	return nil
}

func appendUniqueUse(uses []providerconfig.CredentialUse, use providerconfig.CredentialUse) []providerconfig.CredentialUse {
	for _, old := range uses {
		if old.RouteID == use.RouteID && len(old.Modes) == 1 && old.Modes[0] == use.Modes[0] {
			return uses
		}
	}
	return append(uses, use)
}

func appendSourcePlan(plans []PrivateProviderSourcePlan, account catalog.Account, sourceID string, cfg Config) []PrivateProviderSourcePlan {
	for _, old := range plans {
		if old.SourceID == sourceID {
			return plans
		}
	}
	path, kind := cfg.CodexHome, "codex.vendor-home"
	if account.SelectionOrder == catalog.SelectionFirst {
		path, kind = cfg.ClaudeCredentialsPath, "anthropic.vendor-credentials"
	}
	return append(plans, PrivateProviderSourcePlan{SourceID: sourceID, AccountID: account.AccountID, VendorID: account.VendorID, Kind: kind, Ownership: "unqualified", LocatorPath: path})
}

func legacyHold(id string, err error) error {
	return &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: id, Reason: err.Error(), Hold: true}
}
func firstValidationError(report providerconfig.ValidationReport) error {
	e := report.Errors[0]
	return fmt.Errorf("provider import desired %s: %s", e.Path, e.Message)
}
func vendorValues(m map[string]providerconfig.Vendor) []providerconfig.Vendor {
	keys := sortedKeys(m)
	out := make([]providerconfig.Vendor, 0, len(keys))
	for _, key := range keys {
		out = append(out, m[key])
	}
	return out
}
func accountValues(m map[string]catalog.Account) []providerconfig.Account {
	keys := sortedKeys(m)
	out := make([]providerconfig.Account, 0, len(keys))
	for _, key := range keys {
		a := m[key]
		out = append(out, providerconfig.Account{ID: a.AccountID, VendorID: a.VendorID, Label: a.OperatorLabel, Enabled: true})
	}
	return out
}
func mapLaneValues(m map[string]providerconfig.BillingLane) []providerconfig.BillingLane {
	keys := sortedKeys(m)
	out := make([]providerconfig.BillingLane, 0, len(keys))
	for _, key := range keys {
		out = append(out, m[key])
	}
	return out
}
func mapCredentialValues(m map[string]providerconfig.CredentialReference) []providerconfig.CredentialReference {
	keys := sortedKeys(m)
	out := make([]providerconfig.CredentialReference, 0, len(keys))
	for _, key := range keys {
		out = append(out, m[key])
	}
	return out
}
func mapRouteValues(m map[string]providerconfig.Route) []providerconfig.Route {
	keys := sortedKeys(m)
	out := make([]providerconfig.Route, 0, len(keys))
	for _, key := range keys {
		out = append(out, m[key])
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func roundTripProjection(projection ProviderProjection, original []catalog.ModelBinding) error {
	byID := make(map[string]catalog.ModelBinding, len(projection.Bindings))
	for _, item := range projection.Bindings {
		byID[string(item.Coordinate.ModelBindingID)] = item
	}
	for _, item := range original {
		if item.ModelSelectionHold || item.Coordinate.VendorModelID == "" {
			continue
		}
		got, ok := byID[string(item.Coordinate.ModelBindingID)]
		if !ok || got.Coordinate != item.Coordinate || got.SelectionOrder != item.SelectionOrder {
			return fmt.Errorf("provider import coordinate round-trip changed binding %q", item.Coordinate.ModelBindingID)
		}
	}
	return nil
}
