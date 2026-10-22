package providerconfig

import "fmt"

// validateNestedBounds is a preflight pass. It inspects only collection
// lengths, then stops all deeper graph traversal when a public candidate is
// oversized.
func validateNestedBounds(r *ValidationReport, d Desired) bool {
	ok := true
	if len(d.DisplayOrder) > maxCollection {
		// The caller also reports this for a stable top-level path; keep the
		// preflight result here without emitting a duplicate issue.
		ok = false
	}
	for i, credential := range d.Credentials {
		if len(credential.Uses) > maxCollection {
			r.errorf(ErrorSchema, fmt.Sprintf("credential_references[%d].uses", i), "too many credential use grants")
			ok = false
			continue
		}
		for j, use := range credential.Uses {
			if len(use.Modes) > maxCollection {
				r.errorf(ErrorSchema, fmt.Sprintf("credential_references[%d].uses[%d].execution_modes", i, j), "too many execution modes")
				ok = false
			}
		}
	}
	for i, policy := range d.Fallbacks {
		if len(policy.Ordered) > maxCollection {
			r.errorf(ErrorSchema, fmt.Sprintf("fallback_policies[%d].ordered", i), "too many fallback steps")
			ok = false
		}
	}
	return ok
}
