package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveLocalModelTarget(ctx context.Context, authority *config.Authority, resources *providerhost.Resources, bindingID string) (uint64, string, string, error) {
	if authority == nil || resources == nil || resources.Runtime == nil || bindingID == "" {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	snapshot, err := authority.Read(ctx)
	if err != nil || snapshot.Config.Providers == nil {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	state, _, err := config.ValidateProviderState(snapshot.Config.Providers.DeepCopy(), providerconfig.DefaultRegistry())
	if err != nil || state.Desired.SchemaVersion == 0 {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	diagnostics := resources.Runtime.Diagnostics()
	if diagnostics.ActiveRevision != snapshot.Revision {
		return 0, "", "", &onboardinglocal.Error{Cause: "configuration_stale", Message: "Provider runtime changed; refresh the selected local model binding."}
	}
	if diagnostics.Closed || diagnostics.Held {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is not active."}
	}
	var selected providerconfig.Binding
	for _, binding := range state.Desired.Bindings {
		if binding.ID == bindingID {
			selected = binding
			break
		}
	}
	if selected.ID == "" || !selected.Enabled || selected.VendorModelID == "" || selected.Mode != seam.ExecutionModeOrdinary {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is unavailable."}
	}
	var route providerconfig.Route
	for _, candidate := range state.Desired.Routes {
		if candidate.ID == selected.RouteID {
			route = candidate
			break
		}
	}
	if route.ID == "" || route.TypeID != providerconfig.RouteTypeOllamaLocalProxy || !route.Enabled || state.RouteGenerations[route.ID] < 1 {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected binding is not an active local Ollama route."}
	}
	accounts := map[string]providerconfig.Account{}
	for _, account := range state.Desired.Accounts {
		accounts[account.ID] = account
	}
	vendors := map[string]providerconfig.Vendor{}
	for _, vendor := range state.Desired.Vendors {
		vendors[vendor.ID] = vendor
	}
	account := accounts[route.AccountID]
	if !account.Enabled || vendors[account.VendorID].Enabled == false {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected binding account is not active."}
	}
	active := false
	for _, row := range diagnostics.Bindings {
		b := row.Binding
		if string(b.ModelBindingID) == bindingID && string(b.AccountID) == account.ID && string(b.RouteInstanceID) == route.ID && string(b.RouteTypeID) == route.TypeID && b.RouteGeneration == state.RouteGenerations[route.ID] && b.VendorModelID == selected.VendorModelID && row.Metadata.VendorID == account.VendorID && row.Metadata.BillingLaneID == selected.BillingLaneID && b.ExecutionMode == seam.ExecutionModeOrdinary && string(row.CredentialReference) == route.CredentialID {
			active = true
			break
		}
	}
	if !active {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local model binding is not runtime active."}
	}
	baseURL, err := localRouteBaseURL(route)
	if err != nil {
		return 0, "", "", &onboardinglocal.Error{Cause: "binding_unavailable", Message: "The selected local Ollama endpoint is unavailable."}
	}
	final, finalErr := authority.Read(ctx)
	if finalErr != nil || final.Revision != snapshot.Revision {
		return 0, "", "", &onboardinglocal.Error{Cause: "configuration_stale", Message: "Configuration changed while resolving the selected local model binding."}
	}
	return snapshot.Revision, baseURL, selected.VendorModelID, nil
}

func localRouteBaseURL(route providerconfig.Route) (string, error) {
	registry := providerconfig.DefaultRegistry()
	descriptor, ok := registry.Lookup(route.TypeID)
	if !ok || descriptor.ValidateSettings(route.Settings) != nil {
		return "", fmt.Errorf("invalid local route settings")
	}
	var settings struct {
		SchemaVersion      int    `json:"schema_version"`
		BaseURL            string `json:"base_url"`
		ProtocolContractID string `json:"protocol_contract_id,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(route.Settings))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&settings) != nil || decoder.Decode(&struct{}{}) != io.EOF || settings.BaseURL == "" {
		return "", fmt.Errorf("invalid local route settings")
	}
	return settings.BaseURL, nil
}
