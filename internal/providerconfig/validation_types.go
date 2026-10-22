package providerconfig

type ErrorCode string

const (
	ErrorSchema              ErrorCode = "providerconfig.schema"
	ErrorDuplicateID         ErrorCode = "providerconfig.duplicate_id"
	ErrorInvalidReference    ErrorCode = "providerconfig.invalid_reference"
	ErrorAccountCrossing     ErrorCode = "providerconfig.account_crossing"
	ErrorInvalidMode         ErrorCode = "providerconfig.invalid_mode"
	ErrorUnsupportedMode     ErrorCode = "providerconfig.unsupported_mode"
	ErrorInvalidBillingClass ErrorCode = "providerconfig.invalid_billing_class"
	ErrorInvalidSettings     ErrorCode = "providerconfig.invalid_settings"
	ErrorUnknownDescriptor   ErrorCode = "providerconfig.unknown_descriptor"
	ErrorDuplicateGrant      ErrorCode = "providerconfig.duplicate_grant"
	ErrorMissingGrant        ErrorCode = "providerconfig.missing_grant"
	ErrorFallbackCycle       ErrorCode = "providerconfig.fallback_cycle"
	ErrorDuplicateStep       ErrorCode = "providerconfig.duplicate_step"
	ErrorDefaultUnavailable  ErrorCode = "providerconfig.default_unavailable"
)

type HoldCode string

const (
	HoldUnknownRouteDescriptor HoldCode = "providerconfig.hold.unknown_route_descriptor"
	HoldDisabledEntity         HoldCode = "providerconfig.hold.disabled_entity"
	HoldCredentialResolution   HoldCode = "providerconfig.hold.credential_resolution"
	HoldCapabilityUnproven     HoldCode = "providerconfig.hold.capability_unproven"
	HoldSpendPolicyUnresolved  HoldCode = "providerconfig.hold.spend_policy_unresolved"
	HoldActivationRequired     HoldCode = "providerconfig.hold.activation_required"
	HoldRoutePolicyUnresolved  HoldCode = "providerconfig.hold.route_policy_unresolved"
)

type ValidationError struct {
	Code    ErrorCode `json:"code"`
	Path    string    `json:"path"`
	Message string    `json:"message"`
}

// ValidationHold describes saved intent that needs an authority-owned action
// or evidence before it can be selected. A hold never authorizes dispatch.
type ValidationHold struct {
	Code    HoldCode `json:"code"`
	Path    string   `json:"path"`
	Message string   `json:"message"`
	Action  string   `json:"action"`
}

type ValidationReport struct {
	Errors []ValidationError `json:"errors"`
	Holds  []ValidationHold  `json:"holds"`
}

// Valid reports structural validity only. It is never a provider dispatch or
// activation readiness verdict; authority-owned holds remain separate.
func (r ValidationReport) Valid() bool     { return len(r.Errors) == 0 }
func (r ValidationReport) HasErrors() bool { return len(r.Errors) != 0 }

// ValidationOptions supplies evidence owned by later authorities. A nil map
// deliberately means “unresolved”; structural validation never invents it.
type ValidationOptions struct {
	CredentialReady map[string]bool
	CapabilityReady map[string]bool // keyed by model_binding_id
	SpendPolicyIDs  map[string]struct{}
}

func (d Desired) Validate(registry Registry) ValidationReport { return Validate(d, registry) }
func Validate(d Desired, registry Registry) ValidationReport {
	return ValidateWithOptions(d, registry, ValidationOptions{})
}
