package seam

import (
	"context"
	"time"
)

const (
	CodeOrphanHeld       Code = "ERR-ORPHAN-HELD"
	SchemaOrphanReleased      = "gormlin.conversation.orphan-released.v1"
)

// HostProcessIdentity is captured by the host, never accepted from a page.
// CreationToken is an opaque, exact OS process incarnation value, not a
// formatted clock. Linux includes the boot identity and /proc starttime ticks.
type HostProcessIdentity struct {
	MachineID     string `json:"machine_id"`
	PID           uint32 `json:"pid"`
	CreationToken string `json:"creation_token"`
}

type HostProcessObservation struct {
	State      string    `json:"state"` // alive, dead, unavailable, failed, unsupported, interrupted
	Reason     string    `json:"reason"`
	ObservedAt time.Time `json:"observed_at"`
}

type HostProcessObserver func(context.Context, HostProcessIdentity) HostProcessObservation

type OrphanInspectRequest struct {
	// Recovery is host-only AI provenance. GUI requests leave it nil.
	Recovery *WorkerRecoveryInvocation `json:"-"`
	AttachmentCoordinate
	OperationID        OpaqueID `json:"operation_id"`
	ExpectedHeadID     OpaqueID `json:"expected_head_id"`
	ExpectedGeneration int      `json:"expected_generation"`
}

type OrphanInspection struct {
	ObservationID  OpaqueID               `json:"observation_id"`
	OperationID    OpaqueID               `json:"operation_id"`
	ConversationID OpaqueID               `json:"conversation_id"`
	HeadID         OpaqueID               `json:"head_id"`
	Generation     int                    `json:"generation"`
	Owner          HostProcessObservation `json:"owner"`
	ReleaseAction  string                 `json:"release_action,omitempty"`
	ReleaseAllowed bool                   `json:"release_allowed"`
	RemoteOutcome  string                 `json:"remote_outcome"`
	Message        string                 `json:"message"`
}

type OrphanReleaseCommand struct {
	OrphanInspectRequest
	CommandID              OpaqueID `json:"command_id"`
	ObservationID          OpaqueID `json:"observation_id"`
	AcknowledgeUncertainty bool     `json:"acknowledge_uncertainty"`
}

// Release is a local ownership resolution, never a provider terminal receipt.
type OrphanReleaseReply struct {
	CommandID         OpaqueID  `json:"command_id"`
	ReceiptID         OpaqueID  `json:"receipt_id"`
	ActionOperationID OpaqueID  `json:"action_operation_id"`
	OperationID       OpaqueID  `json:"operation_id"`
	ConversationID    OpaqueID  `json:"conversation_id"`
	HeadID            OpaqueID  `json:"head_id"`
	Generation        int       `json:"generation"`
	Outcome           string    `json:"outcome"`        // released_unobserved or abandoned_unobserved
	RemoteOutcome     string    `json:"remote_outcome"` // unobserved
	CreatedAt         time.Time `json:"created_at"`
	Message           string    `json:"message"`
}

type OrphanRecovery interface {
	InspectOrphan(context.Context, OrphanInspectRequest) (OrphanInspection, error)
	ReleaseOrphan(context.Context, OrphanReleaseCommand) (OrphanReleaseReply, error)
}
