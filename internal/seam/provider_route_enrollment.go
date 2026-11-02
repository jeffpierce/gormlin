package seam

import (
	"context"
	"encoding/json"
)

const ProviderRouteEnrollmentSchema = "gormlin.provider.route-enroll.v2"

// ProviderRouteEnrollment creates account, payer, credential and route intent;
// it deliberately has no model-selection or binding field.
type ProviderRouteEnrollment struct {
	CommandID              OpaqueID        `json:"command_id"`
	ExpectedRevision       uint64          `json:"expected_revision,omitempty"`
	RouteTypeID            string          `json:"route_type_id"`
	ExecutionMode          ExecutionMode   `json:"execution_mode"`
	NativeExecutable       string          `json:"native_executable,omitempty"`
	NativeInstallationPath string          `json:"native_installation_path,omitempty"`
	AccountID              string          `json:"account_id"`
	AccountLabel           string          `json:"account_label"`
	AccountPurpose         string          `json:"account_purpose"`
	BillingLaneID          string          `json:"billing_lane_id"`
	BillingLaneLabel       string          `json:"billing_lane_label"`
	RouteInstanceID        string          `json:"route_instance_id"`
	RouteLabel             string          `json:"route_label"`
	CredentialSourceID     string          `json:"credential_source_id"`
	CredentialSourceKind   string          `json:"credential_source_kind,omitempty"`
	CredentialReferenceID  string          `json:"credential_reference_id"`
	BaseURL                string          `json:"base_url"`
	EnvironmentName        string          `json:"environment_name"`
	LocalOnly              bool            `json:"local_only"`
	RouteSettings          json.RawMessage `json:"route_settings,omitempty"`
}

type ProviderRouteEnrollmentReply struct {
	SchemaVersion         string           `json:"schema_version"`
	CommandID             OpaqueID         `json:"command_id"`
	ReceiptID             OpaqueID         `json:"receipt_id"`
	ResultingRevision     uint64           `json:"resulting_revision"`
	AccountID             string           `json:"account_id"`
	RouteInstanceID       string           `json:"route_instance_id"`
	CredentialReferenceID string           `json:"credential_reference_id"`
	Topology              ProviderTopology `json:"topology"`
}

type ProviderRouteEnrollmentAdmin interface {
	EnrollProviderRoute(context.Context, ProviderRouteEnrollment, SurfaceEndpoint) (ProviderRouteEnrollmentReply, error)
}
