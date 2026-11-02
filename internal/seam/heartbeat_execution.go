package seam

import "time"

// HeartbeatExecutionObservation is derived on read, never persisted on the
// occurrence. Active states require the exact invocation in the current host's
// activity authority; retained dispatch state alone is not process liveness.
type HeartbeatExecutionObservation struct {
	State        HeartbeatExecutionState `json:"state"`
	Scope        HeartbeatExecutionScope `json:"scope"`
	ObservedAt   time.Time               `json:"observed_at"`
	Reason       string                  `json:"reason,omitempty"`
	OperationID  OpaqueID                `json:"operation_id,omitempty"`
	InvocationID OpaqueID                `json:"invocation_id,omitempty"`
	ReceiptID    OpaqueID                `json:"receipt_id,omitempty"`
}
