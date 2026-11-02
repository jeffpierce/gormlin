package seam

import "time"

type BrowserActor struct {
	OperationID        OpaqueID  `json:"operation_id"`
	ConversationID     OpaqueID  `json:"conversation_id"`
	StandingAgentID    OpaqueID  `json:"standing_agent_id"`
	HostID             OpaqueID  `json:"host_id"`
	EndpointID         OpaqueID  `json:"endpoint_id"`
	AttachmentID       OpaqueID  `json:"attachment_id"`
	AttachmentRevision int64     `json:"attachment_revision"`
	AcceptedAt         time.Time `json:"accepted_at"`
}

type BrowserOwnership struct {
	Revision         uint64            `json:"revision"`
	State            BrowserOwnerState `json:"state"`
	AutoAcquire      bool              `json:"auto_acquire"`
	Owner            *BrowserActor     `json:"owner"`
	PreviousOwner    *BrowserActor     `json:"previous_owner"`
	Resumable        bool              `json:"resumable"`
	ExpiresAt        *time.Time        `json:"expires_at"`
	Cause            string            `json:"cause"`
	ChangedAt        *time.Time        `json:"changed_at,omitempty"`
	EffectUnobserved bool              `json:"effect_unobserved"`
}
