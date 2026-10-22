package seam

import "time"

// DispatchStateView reports retained admission facts, not process liveness or
// proof that a provider effect occurred. SameEndpoint compares incarnations;
// neither value authorizes takeover or replay. Original input remains in the
// accepted frame outside committed provider history.
type DispatchStateView struct {
	OperationID              OpaqueID   `json:"operation_id"`
	CommandID                OpaqueID   `json:"command_id"`
	State                    string     `json:"state"`
	Active                   bool       `json:"active"`
	ExpectedHeadID           OpaqueID   `json:"expected_head_id"`
	ExpectedGeneration       int        `json:"expected_generation"`
	AcceptedAt               time.Time  `json:"accepted_at"`
	EffectStartedAt          *time.Time `json:"effect_started_at"`
	OwningEndpointID         OpaqueID   `json:"owning_endpoint_id"`
	OwningEndpointGeneration int64      `json:"owning_endpoint_generation"`
	SameEndpoint             bool       `json:"same_endpoint"`
}
