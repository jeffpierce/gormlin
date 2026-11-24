package seam

const ProviderModelRemoveSchema = "gormlin.provider.models.remove.v1"

// ProviderModelRemove removes one exact binding without changing any other
// provider coordinate or selection.
type ProviderModelRemove struct {
	CommandID             OpaqueID          `json:"command_id"`
	ExpectedRevision      uint64            `json:"expected_revision,omitempty"`
	TargetBinding         BindingCoordinate `json:"target_binding"`
	CredentialReferenceID string            `json:"credential_reference_id"`
	BillingLaneID         string            `json:"billing_lane_id"`
}

type ProviderModelRemoveReply struct {
	SchemaVersion     string           `json:"schema_version"`
	CommandID         OpaqueID         `json:"command_id"`
	ReceiptID         OpaqueID         `json:"receipt_id"`
	ResultingRevision uint64           `json:"resulting_revision"`
	ModelBindingID    string           `json:"model_binding_id"`
	Topology          ProviderTopology `json:"topology"`
}
