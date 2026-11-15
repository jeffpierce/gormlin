package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveLocalModelTarget resolves a model binding to the local Ollama endpoint
// and model that onboarding pulls into. Each refusal logs its own reason beside
// the wire cause, which stays binding_unavailable or configuration_stale.
func resolveLocalModelTarget(ctx context.Context, authority *config.Authority, resources *providerhost.Resources, bindingID string, log *slog.Logger) (uint64, string, string, error) {
	var revision uint64
	refuse := func(reason, cause, message string, attrs ...any) (uint64, string, string, error) {
		log.InfoContext(ctx, "local model target refused", append([]any{"module", string(seam.ModuleProviderOllama),
			"receipt", true, "model_binding_id", bindingID, "config_revision", revision,
			"reason", reason, "cause", cause}, attrs...)...)
		return 0, "", "", &onboardinglocal.Error{Cause: cause, Message: message}
	}
	const unavailable = "The selected local model binding is unavailable."
	switch {
	case authority == nil:
		return refuse("configuration_unwired", "binding_unavailable", unavailable)
	case resources == nil || resources.Runtime == nil:
		return refuse("provider_runtime_unwired", "binding_unavailable", unavailable)
	case bindingID == "":
		return refuse("binding_id_missing", "binding_unavailable", unavailable)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		return refuse("configuration_read_failed", "binding_unavailable", unavailable, "error_type", fmt.Sprintf("%T", err), "error", err.Error())
	}
	revision = snapshot.Revision
	if snapshot.Config.Providers == nil {
		return refuse("provider_configuration_absent", "binding_unavailable", unavailable)
	}
	state, _, err := config.ValidateProviderState(snapshot.Config.Providers.DeepCopy(), providerconfig.DefaultRegistry())
	if err != nil {
		return refuse("provider_state_invalid", "binding_unavailable", unavailable, "error_type", fmt.Sprintf("%T", err), "error", err.Error())
	}
	if state.Desired.SchemaVersion == 0 {
		return refuse("provider_state_empty", "binding_unavailable", unavailable)
	}
	diagnostics := resources.Runtime.Diagnostics()
	if diagnostics.Closed || diagnostics.Held {
		return refuse("provider_runtime_inactive", "binding_unavailable", "The selected local model binding is not active.",
			"runtime_closed", diagnostics.Closed, "runtime_held", diagnostics.Held)
	}
	var selected providerconfig.Binding
	for _, binding := range state.Desired.Bindings {
		if binding.ID == bindingID {
			selected = binding
			break
		}
	}
	switch {
	case selected.ID == "":
		return refuse("binding_missing", "binding_unavailable", unavailable)
	case !selected.Enabled:
		return refuse("binding_disabled", "binding_unavailable", unavailable)
	case selected.VendorModelID == "":
		return refuse("binding_model_missing", "binding_unavailable", unavailable)
	case selected.Mode != seam.ExecutionModeOrdinary:
		return refuse("binding_mode_not_ordinary", "binding_unavailable", unavailable, "execution_mode", selected.Mode)
	}
	var route providerconfig.Route
	for _, candidate := range state.Desired.Routes {
		if candidate.ID == selected.RouteID {
			route = candidate
			break
		}
	}
	const notLocalRoute = "The selected binding is not an active local Ollama route."
	switch {
	case route.ID == "":
		return refuse("route_missing", "binding_unavailable", notLocalRoute, "route_id", selected.RouteID)
	case route.TypeID != providerconfig.RouteTypeOllamaLocalProxy:
		return refuse("route_not_local_ollama", "binding_unavailable", notLocalRoute, "route_id", route.ID, "route_type_id", route.TypeID)
	case !route.Enabled:
		return refuse("route_disabled", "binding_unavailable", notLocalRoute, "route_id", route.ID)
	case state.RouteGenerations[route.ID] < 1:
		return refuse("route_generation_unset", "binding_unavailable", notLocalRoute, "route_id", route.ID)
	}
	var account providerconfig.Account
	for _, candidate := range state.Desired.Accounts {
		if candidate.ID == route.AccountID {
			account = candidate
			break
		}
	}
	vendorEnabled := false
	for _, vendor := range state.Desired.Vendors {
		if vendor.ID == account.VendorID {
			vendorEnabled = vendor.Enabled
			break
		}
	}
	if !account.Enabled || !vendorEnabled {
		return refuse("account_inactive", "binding_unavailable", "The selected binding account is not active.",
			"account_id", route.AccountID, "account_found", account.ID != "", "account_enabled", account.Enabled,
			"vendor_id", account.VendorID, "vendor_enabled", vendorEnabled)
	}
	if field := runtimeBindingMismatch(diagnostics.Bindings, selected, route, account, state.RouteGenerations[route.ID]); field != "" {
		return refuse("runtime_binding_mismatch", "binding_unavailable", "The selected local model binding is not runtime active.",
			"differing_field", field, "route_id", route.ID)
	}
	baseURL, err := localRouteBaseURL(route)
	if err != nil {
		return refuse("endpoint_settings_invalid", "binding_unavailable", "The selected local Ollama endpoint is unavailable.", "route_id", route.ID)
	}
	final, finalErr := authority.Read(ctx)
	if finalErr != nil {
		return refuse("configuration_reread_failed", "configuration_stale", "Configuration changed while resolving the selected local model binding.",
			"error_type", fmt.Sprintf("%T", finalErr), "error", finalErr.Error())
	}
	if final.Revision != snapshot.Revision && !sameLocalModelTarget(snapshot, final, bindingID) {
		return refuse("configuration_changed", "configuration_stale", "The selected local model, account, route or endpoint changed while resolving it. Choose the intended target again.",
			"observed_revision", final.Revision)
	}
	return final.Revision, baseURL, selected.VendorModelID, nil
}

// runtimeBindingMismatch names the first field in which the runtime's row for the
// binding differs from the desired configuration, "binding_not_running" when the
// runtime has no row for it, or "" when a row matches.
func runtimeBindingMismatch(rows []providerruntime.BindingSnapshot, binding providerconfig.Binding,
	route providerconfig.Route, account providerconfig.Account, generation int) string {
	mismatch := "binding_not_running"
	for _, row := range rows {
		b := row.Binding
		if string(b.ModelBindingID) != binding.ID {
			continue
		}
		field := ""
		switch {
		case string(b.AccountID) != account.ID:
			field = "account_id"
		case string(b.RouteInstanceID) != route.ID:
			field = "route_instance_id"
		case string(b.RouteTypeID) != route.TypeID:
			field = "route_type_id"
		case b.RouteGeneration != generation:
			field = "route_generation"
		case b.VendorModelID != binding.VendorModelID:
			field = "vendor_model_id"
		case row.Metadata.VendorID != account.VendorID:
			field = "vendor_id"
		case row.Metadata.BillingLaneID != binding.BillingLaneID:
			field = "billing_lane_id"
		case b.ExecutionMode != seam.ExecutionModeOrdinary:
			field = "execution_mode"
		case string(row.CredentialReference) != route.CredentialID:
			field = "credential_reference"
		}
		if field == "" {
			return ""
		}
		mismatch = field
	}
	return mismatch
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
