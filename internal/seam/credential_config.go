package seam

// CredentialGrant is the exact account-owned route permission carried between
// ConfigAuthority and CredentialReferenceAuthority. It contains no auth material.
type CredentialGrant struct {
	RouteInstanceID         string        `json:"route_instance_id"`
	RouteTypeID             string        `json:"route_type_id"`
	Mode                    ExecutionMode `json:"execution_mode"`
	ExpectedCredentialClass string        `json:"expected_credential_class"`
}

// CredentialConfigValidationRequest is checked in the same step that
// writes the configuration. ConfigAuthority is the sole owner of desired account/route intent.
// Enabled is required for register_reference and absent for other actions.
type CredentialConfigValidationRequest struct {
	Action         string
	ConfigRevision ConfigRevision
	AccountID      string
	ReferenceID    string
	SourceID       string
	Grants         []CredentialGrant
	Enabled        *bool
}
