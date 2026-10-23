package providerconfig

import "fmt"

func ValidateWithOptions(d Desired, registry Registry, options ValidationOptions) ValidationReport {
	var report ValidationReport
	if d.SchemaVersion != SchemaVersion {
		report.errorf(ErrorSchema, "schema_version", "schema version %d is not supported (want %d)", d.SchemaVersion, SchemaVersion)
	}
	if len(d.Vendors) > maxCollection || len(d.Accounts) > maxCollection || len(d.BillingLanes) > maxCollection || len(d.Credentials) > maxCollection || len(d.Routes) > maxCollection || len(d.Bindings) > maxCollection || len(d.Fallbacks) > maxCollection {
		report.errorf(ErrorSchema, "", "provider configuration exceeds the bounded entity limit of %d", maxCollection)
		return report
	}
	if len(d.DisplayOrder) > maxCollection {
		report.errorf(ErrorSchema, "display_order", "display order exceeds the bounded entity limit of %d", maxCollection)
	}
	if !validateNestedBounds(&report, d) {
		return report
	}
	vendors := make(map[string]Vendor, len(d.Vendors))
	accounts := make(map[string]Account, len(d.Accounts))
	lanes := make(map[string]BillingLane, len(d.BillingLanes))
	credentials := make(map[string]CredentialReference, len(d.Credentials))
	routes := make(map[string]Route, len(d.Routes))
	bindings := make(map[string]Binding, len(d.Bindings))
	for i, item := range d.Vendors {
		path := fmt.Sprintf("vendors[%d]", i)
		if err := boundedID(item.ID, path+".vendor_id"); err != nil {
			report.error(ErrorSchema, path+".vendor_id", err)
		} else if duplicate(vendors, item.ID) {
			report.errorf(ErrorDuplicateID, path+".vendor_id", "vendor id %q is repeated", item.ID)
		} else {
			vendors[item.ID] = item
		}
		if item.Label != "" {
			report.display(path+".label", item.Label, maxLabelBytes)
		}
	}
	for i, item := range d.Accounts {
		path := fmt.Sprintf("accounts[%d]", i)
		if err := boundedID(item.ID, path+".account_id"); err != nil {
			report.error(ErrorSchema, path+".account_id", err)
		} else if duplicate(accounts, item.ID) {
			report.errorf(ErrorDuplicateID, path+".account_id", "account id %q is repeated", item.ID)
		} else {
			accounts[item.ID] = item
		}
		if item.VendorID != "" {
			if err := boundedID(item.VendorID, path+".vendor_id"); err != nil {
				report.error(ErrorSchema, path+".vendor_id", err)
			}
		}
		if item.VendorID == "" {
			report.errorf(ErrorInvalidReference, path+".vendor_id", "account vendor id is required")
		} else if _, ok := vendors[item.VendorID]; !ok {
			report.errorf(ErrorInvalidReference, path+".vendor_id", "vendor %q is not present", item.VendorID)
		}
		if item.Label != "" {
			report.display(path+".label", item.Label, maxLabelBytes)
		}
		if item.Purpose != "" {
			report.display(path+".purpose", item.Purpose, maxPurposeBytes)
		}
	}
	// Shortnames are checked as a set, not per row: the rule is that one
	// shortname names one account (account_shortname.go).
	validateAccountShortnames(&report, d)
	validateFullInputWindow(&report, d)
	validateImageGeneration(&report, d)
	validatePlanCredit(&report, d)
	for i, item := range d.BillingLanes {
		path := fmt.Sprintf("billing_lanes[%d]", i)
		if err := boundedID(item.ID, path+".billing_lane_id"); err != nil {
			report.error(ErrorSchema, path+".billing_lane_id", err)
		} else if duplicate(lanes, item.ID) {
			report.errorf(ErrorDuplicateID, path+".billing_lane_id", "billing lane id %q is repeated", item.ID)
		} else {
			lanes[item.ID] = item
		}
		if item.IntendedClass == "" || !validBillingClass(item.IntendedClass) {
			report.errorf(ErrorInvalidBillingClass, path+".intended_class", "billing class %q is not one of subscription, metered-api, local", item.IntendedClass)
		}
		if item.Label != "" {
			report.display(path+".label", item.Label, maxLabelBytes)
		}
	}
	for i, item := range d.Credentials {
		path := fmt.Sprintf("credential_references[%d]", i)
		if err := boundedID(item.ID, path+".credential_reference_id"); err != nil {
			report.error(ErrorSchema, path+".credential_reference_id", err)
		} else if duplicate(credentials, item.ID) {
			report.errorf(ErrorDuplicateID, path+".credential_reference_id", "credential reference id %q is repeated", item.ID)
		} else {
			credentials[item.ID] = item
		}
		if item.AccountID == "" {
			report.errorf(ErrorInvalidReference, path+".account_id", "credential account id is required")
		} else if _, ok := accounts[item.AccountID]; !ok {
			report.errorf(ErrorInvalidReference, path+".account_id", "account %q is not present", item.AccountID)
		}
		if item.AccountID != "" {
			if err := boundedID(item.AccountID, path+".account_id"); err != nil {
				report.error(ErrorSchema, path+".account_id", err)
			}
		}
		if err := boundedID(item.SourceID, path+".source_id"); err != nil {
			report.error(ErrorSchema, path+".source_id", err)
		}
		for j, use := range item.Uses {
			usePath := fmt.Sprintf("%s.uses[%d]", path, j)
			if use.RouteID != "" {
				if err := boundedID(use.RouteID, usePath+".route_instance_id"); err != nil {
					report.error(ErrorSchema, usePath+".route_instance_id", err)
				}
			}
			if use.ExpectedCredentialClass != "" {
				if err := boundedID(use.ExpectedCredentialClass, usePath+".expected_credential_class"); err != nil {
					report.error(ErrorSchema, usePath+".expected_credential_class", err)
				}
			}
		}
	}
	for i, item := range d.Routes {
		path := fmt.Sprintf("routes[%d]", i)
		if err := boundedID(item.TypeID, path+".route_type_id"); err != nil {
			report.error(ErrorSchema, path+".route_type_id", err)
		}
		if err := boundedID(item.ID, path+".route_instance_id"); err != nil {
			report.error(ErrorSchema, path+".route_instance_id", err)
		} else if duplicate(routes, item.ID) {
			report.errorf(ErrorDuplicateID, path+".route_instance_id", "route id %q is repeated", item.ID)
		} else {
			routes[item.ID] = item
		}
		account, accountOK := accounts[item.AccountID]
		if item.AccountID != "" {
			if err := boundedID(item.AccountID, path+".account_id"); err != nil {
				report.error(ErrorSchema, path+".account_id", err)
			}
		}
		if !accountOK {
			report.errorf(ErrorInvalidReference, path+".account_id", "account %q is not present", item.AccountID)
		}
		credential, credentialOK := credentials[item.CredentialID]
		if item.CredentialID != "" {
			if err := boundedID(item.CredentialID, path+".credential_reference_id"); err != nil {
				report.error(ErrorSchema, path+".credential_reference_id", err)
			}
		}
		if !credentialOK {
			report.errorf(ErrorInvalidReference, path+".credential_reference_id", "credential reference %q is not present", item.CredentialID)
		}
		if item.BillingLaneID != "" {
			if err := boundedID(item.BillingLaneID, path+".billing_lane_id"); err != nil {
				report.error(ErrorSchema, path+".billing_lane_id", err)
			} else if lane, ok := lanes[item.BillingLaneID]; !ok {
				report.errorf(ErrorInvalidReference, path+".billing_lane_id", "billing lane %q is not present", item.BillingLaneID)
			} else if descriptor, ok := registry.Lookup(item.TypeID); ok && lane.IntendedClass != descriptor.IntendedBillingClass {
				report.errorf(ErrorInvalidBillingClass, path+".billing_lane_id", "lane class %q does not match route class %q", lane.IntendedClass, descriptor.IntendedBillingClass)
			}
		}
		if (item.BillingLaneID == "") != (len(item.Modes) == 0) {
			report.error(ErrorInvalidReference, path, fmt.Errorf("route payer and execution-mode policy must be supplied together"))
		}
		for _, mode := range item.Modes {
			if !mode.Valid() {
				report.errorf(ErrorInvalidMode, path+".execution_modes", "execution mode %q is invalid", mode)
			} else if descriptor, ok := registry.Lookup(item.TypeID); ok && !descriptor.Allows(mode) {
				report.errorf(ErrorUnsupportedMode, path+".execution_modes", "route descriptor %q does not allow mode %q", descriptor.ID, mode)
			} else if credentialOK && descriptor.ID != "" && !hasCredentialGrant(credential, item.ID, mode, descriptor.CredentialClass) {
				report.errorf(ErrorMissingGrant, path+".execution_modes", "credential reference %q has no explicit grant for route %q and mode %q", credential.ID, item.ID, mode)
			}
		}
		descriptor, descriptorOK := registry.Lookup(item.TypeID)
		if !descriptorOK {
			if item.Enabled || len(item.Settings) != 0 {
				report.errorf(ErrorUnknownDescriptor, path+".route_type_id", "route descriptor %q is not registered; disabled routes must have empty settings", item.TypeID)
			} else {
				report.hold(HoldUnknownRouteDescriptor, path, "route descriptor is not registered", "register the route descriptor or import the route disabled with bounded migration provenance")
			}
		} else {
			if len(item.Settings) == 0 && !item.Enabled {
				report.hold(HoldActivationRequired, path+".settings", "disabled route has no registered settings yet", "supply the descriptor's strict non-secret settings before enabling the route")
			} else if err := descriptor.ValidateSettings(item.Settings); err != nil {
				report.error(ErrorInvalidSettings, path+".settings", err)
			}
			if accountOK && account.VendorID != descriptor.VendorID {
				report.errorf(ErrorAccountCrossing, path+".account_id", "account vendor %q does not own route descriptor vendor %q", account.VendorID, descriptor.VendorID)
			}
			if item.Enabled && accountOK && !account.Enabled {
				report.hold(HoldDisabledEntity, path+".account_id", "route belongs to a disabled account", "enable the account or choose an enabled account")
			}
			if item.Enabled && accountOK {
				if vendor, ok := vendors[account.VendorID]; ok && !vendor.Enabled {
					report.hold(HoldDisabledEntity, path+".vendor_id", "route belongs to a disabled vendor", "enable the vendor or choose another account")
				}
			}
		}
		if credentialOK && accountOK && credential.AccountID != account.ID {
			report.errorf(ErrorAccountCrossing, path+".credential_reference_id", "credential reference belongs to account %q, route belongs to %q", credential.AccountID, account.ID)
		}
		if item.Label != "" {
			report.display(path+".label", item.Label, maxLabelBytes)
		}
	}
	for i, item := range d.Bindings {
		path := fmt.Sprintf("bindings[%d]", i)
		if err := boundedID(item.ID, path+".model_binding_id"); err != nil {
			report.error(ErrorSchema, path+".model_binding_id", err)
		} else if duplicate(bindings, item.ID) {
			report.errorf(ErrorDuplicateID, path+".model_binding_id", "model binding id %q is repeated", item.ID)
		} else {
			bindings[item.ID] = item
		}
		if err := boundedText(item.VendorModelID, path+".vendor_model_id", maxModelBytes); err != nil {
			report.error(ErrorSchema, path+".vendor_model_id", err)
		}
		if item.RouteID != "" {
			if err := boundedID(item.RouteID, path+".route_instance_id"); err != nil {
				report.error(ErrorSchema, path+".route_instance_id", err)
			}
		}
		if item.BillingLaneID != "" {
			if err := boundedID(item.BillingLaneID, path+".billing_lane_id"); err != nil {
				report.error(ErrorSchema, path+".billing_lane_id", err)
			}
		}
		if !item.Mode.Valid() {
			report.errorf(ErrorInvalidMode, path+".execution_mode", "execution mode %q is invalid", item.Mode)
		}
		route, routeOK := routes[item.RouteID]
		if !routeOK {
			report.errorf(ErrorInvalidReference, path+".route_instance_id", "route %q is not present", item.RouteID)
			continue
		}
		lane, laneOK := lanes[item.BillingLaneID]
		if !laneOK {
			report.errorf(ErrorInvalidReference, path+".billing_lane_id", "billing lane %q is not present", item.BillingLaneID)
		}
		descriptor, descriptorOK := registry.Lookup(route.TypeID)
		if descriptorOK {
			if !descriptor.Allows(item.Mode) {
				report.errorf(ErrorUnsupportedMode, path+".execution_mode", "route descriptor %q does not allow mode %q", descriptor.ID, item.Mode)
			}
			if laneOK && lane.IntendedClass != descriptor.IntendedBillingClass {
				report.errorf(ErrorInvalidBillingClass, path+".billing_lane_id", "lane class %q does not match route class %q", lane.IntendedClass, descriptor.IntendedBillingClass)
			}
			if credential, credentialOK := credentials[route.CredentialID]; credentialOK && !hasCredentialGrant(credential, route.ID, item.Mode, descriptor.CredentialClass) {
				report.errorf(ErrorMissingGrant, path+".execution_mode", "credential reference %q has no explicit grant for route %q, mode %q, and class %q", credential.ID, route.ID, item.Mode, descriptor.CredentialClass)
			}
		}
		if route.BillingLaneID != "" && (route.BillingLaneID != item.BillingLaneID || !routeModeContains(route.Modes, item.Mode)) {
			report.errorf(ErrorInvalidReference, path, "binding payer or execution mode conflicts with its route policy")
		}
		if item.Label != "" {
			report.display(path+".label", item.Label, maxLabelBytes)
		}
		if item.Enabled && !route.Enabled {
			report.hold(HoldDisabledEntity, path+".route_instance_id", "binding route is disabled", "enable the route or select another binding")
		}
	}
	for i, route := range d.Routes {
		if !route.Enabled || route.BillingLaneID != "" || len(route.Modes) != 0 {
			continue
		}
		if _, _, err := EffectiveRoutePolicy(route, d.Bindings); err != nil {
			report.hold(HoldRoutePolicyUnresolved, fmt.Sprintf("routes[%d]", i), "legacy route payer or execution mode cannot be derived unambiguously", "select a payer lane and permitted execution mode for this route")
		}
	}
	validateCredentialUses(&report, d, routes, registry)
	validateSelections(&report, d, bindings, routes, accounts, vendors, credentials, registry, options)
	validateFallbacks(&report, d, bindings, routes, accounts, vendors, credentials, registry, options)
	validateBindingActivationHolds(&report, d, bindings, routes, credentials, options)
	validateDisplayOrder(&report, d.DisplayOrder, vendors, accounts, lanes, credentials, routes, bindings)
	return report
}

const maxCollection = 4096
