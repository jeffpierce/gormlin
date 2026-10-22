package providerconfig

import "fmt"

func validateSelections(r *ValidationReport, d Desired, bindings map[string]Binding, routes map[string]Route, accounts map[string]Account, vendors map[string]Vendor, credentials map[string]CredentialReference, registry Registry, options ValidationOptions) {
	if d.Defaults.Conversation == nil {
		return
	}
	selection := *d.Defaults.Conversation
	path := "defaults.conversation"
	binding, ok := bindings[selection.BindingID]
	if !ok {
		r.errorf(ErrorInvalidReference, path+".model_binding_id", "model binding %q is not present", selection.BindingID)
		return
	}
	validateSelection(r, path, selection, binding, routes, accounts, vendors, credentials, registry, true)
	routeEnabled := false
	if route, ok := routes[binding.RouteID]; ok {
		routeEnabled = route.Enabled
	}
	if binding.Enabled && routeEnabled && options.CapabilityReady != nil && !options.CapabilityReady[binding.ID] {
		r.hold(HoldCapabilityUnproven, path, "the exact route/model capability has not been proven", "run the route-specific activation/probe and record qualified capability evidence")
	}
	if binding.Enabled && routeEnabled && options.CapabilityReady == nil {
		r.hold(HoldCapabilityUnproven, path, "the exact route/model capability has not been proven", "run the route-specific activation/probe and record qualified capability evidence")
	}
	holdCredentialIfNeeded(r, path, binding, routes, credentials, options)
}

func validateSelection(r *ValidationReport, path string, selection Selection, binding Binding, routes map[string]Route, accounts map[string]Account, vendors map[string]Vendor, credentials map[string]CredentialReference, registry Registry, requireEnabled bool) {
	if !selection.Mode.Valid() {
		r.errorf(ErrorInvalidMode, path+".execution_mode", "execution mode %q is invalid", selection.Mode)
	}
	if selection.Mode != binding.Mode {
		r.errorf(ErrorUnsupportedMode, path+".execution_mode", "selection mode %q does not match binding mode %q", selection.Mode, binding.Mode)
	}
	route, routeOK := routes[binding.RouteID]
	if !routeOK {
		return
	}
	if !route.Enabled {
		if requireEnabled {
			r.errorf(ErrorDefaultUnavailable, path+".route_instance_id", "default route is disabled")
		} else {
			r.hold(HoldDisabledEntity, path+".route_instance_id", "fallback route is disabled", "enable the route or select another binding")
		}
	}
	if !binding.Enabled {
		if requireEnabled {
			r.errorf(ErrorDefaultUnavailable, path+".model_binding_id", "default model binding is disabled")
		} else {
			r.hold(HoldDisabledEntity, path+".model_binding_id", "fallback binding is disabled", "enable the binding or select another binding")
		}
	}
	account, accountOK := accounts[route.AccountID]
	if accountOK && !account.Enabled {
		if requireEnabled {
			r.errorf(ErrorDefaultUnavailable, path+".account_id", "default account is disabled")
		} else {
			r.hold(HoldDisabledEntity, path+".account_id", "fallback account is disabled", "enable the account or select another binding")
		}
	}
	if accountOK {
		if vendor, ok := vendors[account.VendorID]; ok && !vendor.Enabled {
			if requireEnabled {
				r.errorf(ErrorDefaultUnavailable, path+".vendor_id", "default vendor is disabled")
			} else {
				r.hold(HoldDisabledEntity, path+".vendor_id", "fallback vendor is disabled", "enable the vendor or select another binding")
			}
		}
	}
	if credential, ok := credentials[route.CredentialID]; ok && !credential.Enabled {
		if requireEnabled {
			r.errorf(ErrorDefaultUnavailable, path+".credential_reference_id", "default credential reference is disabled")
		} else {
			r.hold(HoldDisabledEntity, path+".credential_reference_id", "fallback credential reference is disabled", "enable the reference after its source is qualified or select another binding")
		}
	}
	if descriptor, ok := registry.Lookup(route.TypeID); ok && !descriptor.Allows(binding.Mode) {
		r.errorf(ErrorUnsupportedMode, path+".execution_mode", "route descriptor does not allow binding mode %q", binding.Mode)
	}
}

func holdCredentialIfNeeded(r *ValidationReport, path string, binding Binding, routes map[string]Route, credentials map[string]CredentialReference, options ValidationOptions) {
	if !binding.Enabled {
		return
	}
	route, ok := routes[binding.RouteID]
	if !ok || !route.Enabled {
		return
	}
	credential, ok := credentials[route.CredentialID]
	if !ok || !credential.Enabled {
		return
	}
	if options.CredentialReady == nil {
		r.hold(HoldCredentialResolution, path, "credential source availability and effective auth are unresolved", "resolve the exact credential reference through CredentialReferenceAuthority")
		return
	}
	if !options.CredentialReady[credential.ID] {
		r.hold(HoldCredentialResolution, path, "credential reference is not qualified for this route", "qualify the exact credential source or select another binding")
	}
}

func validateBindingActivationHolds(r *ValidationReport, d Desired, bindings map[string]Binding, routes map[string]Route, credentials map[string]CredentialReference, options ValidationOptions) {
	referenced := make(map[string]struct{})
	if d.Defaults.Conversation != nil {
		referenced[d.Defaults.Conversation.BindingID] = struct{}{}
	}
	for _, policy := range d.Fallbacks {
		referenced[policy.From.BindingID] = struct{}{}
		for _, step := range policy.Ordered {
			referenced[step.Target.BindingID] = struct{}{}
		}
	}
	for i, binding := range d.Bindings {
		if !binding.Enabled {
			continue
		}
		if _, selected := referenced[binding.ID]; selected {
			continue
		}
		path := fmt.Sprintf("bindings[%d]", i)
		route, routeOK := routes[binding.RouteID]
		if !routeOK || !route.Enabled {
			continue
		}
		if options.CapabilityReady == nil || !options.CapabilityReady[binding.ID] {
			r.hold(HoldCapabilityUnproven, path, "the exact route/model capability has not been proven", "run route-specific activation/probe and record qualified capability evidence")
		}
		holdCredentialIfNeeded(r, path, binding, routes, credentials, options)
	}
}

func validateFallbacks(r *ValidationReport, d Desired, bindings map[string]Binding, routes map[string]Route, accounts map[string]Account, vendors map[string]Vendor, credentials map[string]CredentialReference, registry Registry, options ValidationOptions) {
	policyIDs := make(map[string]struct{}, len(d.Fallbacks))
	edges := make(map[string][]string)
	for i, policy := range d.Fallbacks {
		path := fmt.Sprintf("fallback_policies[%d]", i)
		if err := boundedID(policy.ID, path+".fallback_policy_id"); err != nil {
			r.error(ErrorSchema, path+".fallback_policy_id", err)
		}
		if _, duplicate := policyIDs[policy.ID]; duplicate {
			r.errorf(ErrorDuplicateID, path+".fallback_policy_id", "fallback policy id %q is repeated", policy.ID)
		} else {
			policyIDs[policy.ID] = struct{}{}
		}
		if len(policy.Ordered) == 0 {
			r.errorf(ErrorInvalidReference, path+".ordered", "fallback policy must contain at least one ordered step")
		}
		if policy.From.BindingID != "" {
			if err := boundedID(policy.From.BindingID, path+".from.model_binding_id"); err != nil {
				r.error(ErrorSchema, path+".from.model_binding_id", err)
			}
		}
		from, fromOK := bindings[policy.From.BindingID]
		if !fromOK {
			r.errorf(ErrorInvalidReference, path+".from.model_binding_id", "binding %q is not present", policy.From.BindingID)
		}
		if fromOK {
			validateSelection(r, path+".from", policy.From, from, routes, accounts, vendors, credentials, registry, false)
			holdCredentialIfNeeded(r, path+".from", from, routes, credentials, ValidationOptions{CredentialReady: options.CredentialReady})
		}
		stepIDs := make(map[string]struct{}, len(policy.Ordered))
		for j, step := range policy.Ordered {
			stepPath := fmt.Sprintf("%s.ordered[%d]", path, j)
			if err := boundedID(step.ID, stepPath+".step_id"); err != nil {
				r.error(ErrorSchema, stepPath+".step_id", err)
			} else if _, duplicate := stepIDs[step.ID]; duplicate {
				r.errorf(ErrorDuplicateStep, stepPath+".step_id", "fallback step id %q is repeated", step.ID)
			} else {
				stepIDs[step.ID] = struct{}{}
			}
			if step.SpendPolicyID == "" {
				r.errorf(ErrorInvalidReference, stepPath+".spend_policy_id", "spend policy id is required")
			} else if err := boundedID(step.SpendPolicyID, stepPath+".spend_policy_id"); err != nil {
				r.error(ErrorSchema, stepPath+".spend_policy_id", err)
			} else if options.SpendPolicyIDs == nil {
				r.hold(HoldSpendPolicyUnresolved, stepPath+".spend_policy_id", "spend policy owner and semantics are unresolved", "resolve this exact spend policy through the common policy authority")
			} else if _, exists := options.SpendPolicyIDs[step.SpendPolicyID]; !exists {
				r.hold(HoldSpendPolicyUnresolved, stepPath+".spend_policy_id", "spend policy is not present in the policy authority", "create or select an existing spend policy")
			}
			if step.Target.BindingID != "" {
				if err := boundedID(step.Target.BindingID, stepPath+".target.model_binding_id"); err != nil {
					r.error(ErrorSchema, stepPath+".target.model_binding_id", err)
				}
			}
			target, targetOK := bindings[step.Target.BindingID]
			if !targetOK {
				r.errorf(ErrorInvalidReference, stepPath+".target.model_binding_id", "binding %q is not present", step.Target.BindingID)
				continue
			}
			validateSelection(r, stepPath+".target", step.Target, target, routes, accounts, vendors, credentials, registry, false)
			holdCredentialIfNeeded(r, stepPath+".target", target, routes, credentials, ValidationOptions{CredentialReady: options.CredentialReady})
			if fromOK {
				edges[policy.From.BindingID] = append(edges[policy.From.BindingID], step.Target.BindingID)
			}
			if target.Enabled && options.CapabilityReady == nil {
				r.hold(HoldCapabilityUnproven, stepPath+".target", "the fallback target capability has not been proven", "run target route activation and record qualified capability evidence")
			}
			if target.Enabled && options.CapabilityReady != nil && !options.CapabilityReady[target.ID] {
				r.hold(HoldCapabilityUnproven, stepPath+".target", "the fallback target capability is unavailable", "qualify the target or remove this fallback edge")
			}
		}
	}
	if cycle := findCycle(edges); cycle != "" {
		r.errorf(ErrorFallbackCycle, "fallback_policies", "fallback policy graph contains a cycle through binding %q", cycle)
	}
}

func findCycle(edges map[string][]string) string {
	state := make(map[string]uint8)
	var visit func(string) string
	visit = func(node string) string {
		if state[node] == 1 {
			return node
		}
		if state[node] == 2 {
			return ""
		}
		state[node] = 1
		for _, next := range edges[node] {
			if found := visit(next); found != "" {
				return found
			}
		}
		state[node] = 2
		return ""
	}
	for node := range edges {
		if found := visit(node); found != "" {
			return found
		}
	}
	return ""
}
