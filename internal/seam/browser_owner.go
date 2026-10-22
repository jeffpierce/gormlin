package seam

import "time"

type BrowserActor struct {
	OperationID        OpaqueID  `json:"operation_id"`
	ConversationID     OpaqueID  `json:"conversation_id"`
	StandingAgentID    OpaqueID  `json:"standing_agent_id"`
	PrincipalID        OpaqueID  `json:"principal_id"`
	HostID             OpaqueID  `json:"host_id"`
	EndpointID         OpaqueID  `json:"endpoint_id"`
	EndpointGeneration int64     `json:"endpoint_generation"`
	AttachmentID       OpaqueID  `json:"attachment_id"`
	AttachmentRevision int64     `json:"attachment_revision"`
	AcceptedAt         time.Time `json:"accepted_at"`
}

type BrowserOwnership struct {
	Revision        uint64        `json:"revision"`
	State           string        `json:"state"`
	AutoAcquire     bool          `json:"auto_acquire"`
	Owner           *BrowserActor `json:"owner"`
	PreviousOwner   *BrowserActor `json:"previous_owner"`
	Resumable       bool          `json:"resumable"`
	ExpiresAt       *time.Time    `json:"expires_at"`
	Cause           string        `json:"cause"`
	ReceiptID       OpaqueID      `json:"receipt_id"`
	ChangedAt       *time.Time    `json:"changed_at,omitempty"`
	EffectUncertain bool          `json:"effect_uncertain"`
}

type BrowserOwnershipReceipt struct {
	ReceiptID           OpaqueID         `json:"receipt_id"`
	RecoveryOfReceiptID OpaqueID         `json:"recovery_of_receipt_id,omitempty"`
	OperationID         OpaqueID         `json:"operation_id"`
	ParentOperationID   OpaqueID         `json:"parent_operation_id"`
	TargetID            string           `json:"target_id"`
	Generation          uint64           `json:"generation"`
	Operator            SurfaceEndpoint  `json:"operator"`
	Before              BrowserOwnership `json:"before"`
	After               BrowserOwnership `json:"after"`
	Cause               string           `json:"cause"`
	CreatedAt           time.Time        `json:"created_at"`
}
