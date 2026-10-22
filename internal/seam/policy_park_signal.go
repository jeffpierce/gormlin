package seam

import "context"

// PolicyParkSignal is a host-private live continuation signal. It contains no
// checkpoint or conversation body and is not a Board/page projection.
type PolicyParkSignal struct {
	ParkID      OpaqueID          `json:"park_id"`
	OperationID OpaqueID          `json:"operation_id"`
	State       string            `json:"state"`
	Resume      *PolicyParkResume `json:"resume,omitempty"`
}

// PolicyParkSignalReader reads the exact pending park for message-host control.
type PolicyParkSignalReader interface {
	ReadPolicyParkSignal(context.Context, OpaqueID, OpaqueID) (PolicyParkSignal, error)
}
