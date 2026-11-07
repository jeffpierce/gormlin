package seam

// MessageWorkProducerKind is the canonical accepted-operation producer kind.
// Consumers must not substitute a display name or a shortened family label.
const MessageWorkProducerKind = "message.dispatch"

// DAGRunWorkProducerKind is the producer kind of a Jobs run; its ResourceID is the run id.
const DAGRunWorkProducerKind = "dag.run"

// WorkProducerIdentity names the durable source resource and exact target.
// It is evidence, not a capability. Mutable revisions and process handles are
// intentionally excluded; conversation owns the opaque host capability.
type WorkProducerIdentity struct {
	Kind            string   `json:"kind"`
	ResourceID      OpaqueID `json:"resource_id"`
	PrincipalID     OpaqueID `json:"principal_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	ConversationID  OpaqueID `json:"conversation_id"`
}

// WorkBindingIntent is desired configuration identity, not a runtime binding.
// Route/credential generations are qualified later at provider admission.
type WorkBindingIntent struct {
	ModelBindingID        OpaqueID              `json:"model_binding_id"`
	AccountID             OpaqueID              `json:"account_id"`
	RouteInstanceID       OpaqueID              `json:"route_instance_id"`
	RouteTypeID           OpaqueID              `json:"route_type_id"`
	VendorModelID         string                `json:"vendor_model_id"`
	ExecutionMode         ExecutionMode         `json:"execution_mode"`
	CredentialReferenceID CredentialReferenceID `json:"credential_reference_id"`
	CredentialSourceID    OpaqueID              `json:"credential_source_id"`
	BillingLaneID         OpaqueID              `json:"billing_lane_id"`
}

// UpstreamWorkCoordinate is an all-or-none reference owned by the DAG domain.
type UpstreamWorkCoordinate struct {
	RunID     OpaqueID `json:"run_id"`
	TaskID    OpaqueID `json:"task_id"`
	AttemptID OpaqueID `json:"attempt_id"`
}

const ChildAdmissionSchema = "gormlin.child.admission.v1"
const MaxWorkCommandBytes = 8 << 20
