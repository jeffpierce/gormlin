package providerconfig

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func duplicate[T any](items map[string]T, id string) bool { _, exists := items[id]; return exists }

func (r *ValidationReport) error(code ErrorCode, path string, err error) {
	r.Errors = append(r.Errors, ValidationError{Code: code, Path: path, Message: err.Error()})
}
func (r *ValidationReport) errorf(code ErrorCode, path, format string, args ...any) {
	r.Errors = append(r.Errors, ValidationError{Code: code, Path: path, Message: fmt.Sprintf(format, args...)})
}
func (r *ValidationReport) hold(code HoldCode, path, message, action string) {
	r.Holds = append(r.Holds, ValidationHold{Code: code, Path: path, Message: message, Action: action})
}
func (r *ValidationReport) display(path, value string, max int) {
	if err := boundedDisplayText(value, path, max); err != nil {
		r.error(ErrorSchema, path, err)
	}
}

func hasCredentialGrant(credential CredentialReference, routeID string, mode seam.ExecutionMode, class string) bool {
	for _, use := range credential.Uses {
		if use.RouteID != routeID || use.ExpectedCredentialClass != class {
			continue
		}
		for _, allowed := range use.Modes {
			if allowed == mode {
				return true
			}
		}
	}
	return false
}

func validateCredentialUses(r *ValidationReport, d Desired, routes map[string]Route, registry Registry) {
	for i, credential := range d.Credentials {
		path := fmt.Sprintf("credential_references[%d].uses", i)
		seen := make(map[string]struct{})
		for j, use := range credential.Uses {
			usePath := fmt.Sprintf("%s[%d]", path, j)
			route, routeOK := routes[use.RouteID]
			if !routeOK {
				r.errorf(ErrorInvalidReference, usePath+".route_instance_id", "route %q is not present", use.RouteID)
				continue
			}
			if route.CredentialID != credential.ID {
				r.errorf(ErrorAccountCrossing, usePath+".route_instance_id", "grant does not name the route's credential reference")
			}
			desc, descOK := registry.Lookup(route.TypeID)
			if !descOK {
				continue
			}
			if use.ExpectedCredentialClass != desc.CredentialClass {
				r.errorf(ErrorInvalidReference, usePath+".expected_credential_class", "credential class %q does not match route class %q", use.ExpectedCredentialClass, desc.CredentialClass)
			}
			if len(use.Modes) == 0 {
				r.errorf(ErrorInvalidMode, usePath+".execution_modes", "at least one explicit execution mode is required")
			}
			for k, mode := range use.Modes {
				if !desc.Allows(mode) {
					r.errorf(ErrorUnsupportedMode, fmt.Sprintf("%s.execution_modes[%d]", usePath, k), "route descriptor does not allow mode %q", mode)
				}
				key := use.RouteID + "\x00" + string(mode) + "\x00" + use.ExpectedCredentialClass
				if _, exists := seen[key]; exists {
					r.errorf(ErrorDuplicateGrant, usePath, "credential use grant is repeated")
				} else {
					seen[key] = struct{}{}
				}
			}
		}
	}
}

func validateDisplayOrder(r *ValidationReport, order []string, vendors map[string]Vendor, accounts map[string]Account, lanes map[string]BillingLane, credentials map[string]CredentialReference, routes map[string]Route, bindings map[string]Binding) {
	seen := make(map[string]struct{}, len(order))
	for i, id := range order {
		path := fmt.Sprintf("display_order[%d]", i)
		if err := boundedID(id, path); err != nil {
			r.error(ErrorSchema, path, err)
			continue
		}
		if _, exists := seen[id]; exists {
			r.errorf(ErrorDuplicateID, path, "display order id %q is repeated", id)
		} else {
			seen[id] = struct{}{}
		}
		if _, ok := vendors[id]; !ok {
			if _, ok := accounts[id]; !ok {
				if _, ok := lanes[id]; !ok {
					if _, ok := credentials[id]; !ok {
						if _, ok := routes[id]; !ok {
							if _, ok := bindings[id]; !ok {
								r.errorf(ErrorInvalidReference, path, "display order id %q is not a configured entity", id)
							}
						}
					}
				}
			}
		}
	}
}
