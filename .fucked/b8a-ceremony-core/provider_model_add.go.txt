package seam

import "context"

const ProviderModelAddSchema = "gormlin.provider.models.add.v1"

// ProviderModelAdd appends one binding on an already active account/route. The
// base coordinate pins mode and route generation; account, payer and credential
// cannot be changed by choosing another model.
type ProviderModelAdd struct {
	CommandID             OpaqueID          `json:"command_id"`
	ExpectedRevision      uint64            `json:"expected_revision"`
	BaseBinding           BindingCoordinate `json:"base_binding"`
	CredentialReferenceID string            `json:"credential_reference_id"`
	BillingLaneID         string            `json:"billing_lane_id"`
	ModelBindingID        string            `json:"model_binding_id"`
	VendorModelID         string            `json:"vendor_model_id"`
	Label                 string            `json:"label"`
	SelectionSource       string            `json:"selection_source"` // manual | discovered
	ObservationID         string            `json:"observation_id,omitempty"`
}

// Receipt identity is historical. Topology is a separate current observation;
// a replay never claims its original route generation is still active.
type ProviderModelAddReply struct {
	SchemaVersion     string           `json:"schema_version"`
	CommandID         OpaqueID         `json:"command_id"`
	ReceiptID         OpaqueID         `json:"receipt_id"`
	ResultingRevision uint64           `json:"resulting_revision"`
	ModelBindingID    string           `json:"model_binding_id"`
	Topology          ProviderTopology `json:"topology"`
}

type ProviderModelAdmin interface {
	AddModelBinding(context.Context, ProviderModelAdd, SurfaceEndpoint) (ProviderModelAddReply, error)
	RemoveModelBinding(context.Context, ProviderModelRemove, SurfaceEndpoint) (ProviderModelRemoveReply, error)
}
