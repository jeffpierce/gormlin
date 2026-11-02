package seam

import "encoding/json"

const ProviderEnrollmentSchema = "gormlin.provider.enroll.v1"

// ProviderEnrollment names a new account/route/source/payer explicitly. It
// carries an environment variable name for API-key routes, never key material;
// file-backed subscription routes use host-owned source locators. The host
// owns the endpoint and derives source class and vendor from the route.
//
// CredentialSourceKind is the optional, additive way a caller states which of a
// route's registered credential source kinds this enrollment means, for routes
// that have more than one and where a blank name would otherwise pick a
// different one. It is a registered source kind identifier such as
// "anthropic.subscription-protected-token.v1", never key material, a file path
// or an environment variable name. Omitting it keeps each route's documented
// blank-name default (contracts/catalog/provider-enrollment.v1.md source table),
// so every caller written before this field behaves exactly as before. An
// unregistered value, or one not registered for the named route, is refused:
// it never falls back to the default.
type ProviderEnrollment struct {
	CommandID              OpaqueID      `json:"command_id"`
	ExpectedRevision       uint64        `json:"expected_revision"`
	RouteTypeID            string        `json:"route_type_id"`
	ExecutionMode          ExecutionMode `json:"execution_mode,omitempty"`
	NativeExecutable       string        `json:"native_executable,omitempty"`
	NativeInstallationPath string        `json:"native_installation_path,omitempty"`
	AccountID              string        `json:"account_id"`
	AccountLabel           string        `json:"account_label"`
	AccountPurpose         string        `json:"account_purpose"`
	BillingLaneID          string        `json:"billing_lane_id"`
	BillingLaneLabel       string        `json:"billing_lane_label"`
	RouteInstanceID        string        `json:"route_instance_id"`
	RouteLabel             string        `json:"route_label"`
	CredentialSourceID     string        `json:"credential_source_id"`
	CredentialSourceKind   string        `json:"credential_source_kind,omitempty"`
	CredentialReferenceID  string        `json:"credential_reference_id"`
	BaseURL                string        `json:"base_url"`
	EnvironmentName        string        `json:"environment_name"`
	LocalOnly              bool          `json:"local_only"`
	// RouteSettings is the full strict settings record of an OpenAI-compatible
	// route (providerconfig.CompatSettings). Any other route type must leave it empty.
	RouteSettings  json.RawMessage `json:"route_settings,omitempty"`
	ModelBindingID string          `json:"model_binding_id"`
	VendorModelID  string          `json:"vendor_model_id"`
	BindingLabel   string          `json:"binding_label"`
}

type ProviderEnrollmentReply struct {
	SchemaVersion         string           `json:"schema_version"`
	CommandID             OpaqueID         `json:"command_id"`
	ReceiptID             OpaqueID         `json:"receipt_id"`
	ResultingRevision     uint64           `json:"resulting_revision"`
	AccountID             string           `json:"account_id"`
	RouteInstanceID       string           `json:"route_instance_id"`
	ModelBindingID        string           `json:"model_binding_id"`
	CredentialReferenceID string           `json:"credential_reference_id"`
	Topology              ProviderTopology `json:"topology"`
}
