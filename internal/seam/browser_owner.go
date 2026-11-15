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
	Revision        uint64                 `json:"revision"`
	State           BrowserOwnerState      `json:"state"`
	AutoAcquire     bool                   `json:"auto_acquire"`
	LatchDurability BrowserLatchDurability `json:"latch_durability"`
	// Process-local sequence for same-owner-revision ownership/completion and
	// durability observations; it does not change lease guards or operator CAS.
	LatchDurabilityRevision uint64        `json:"latch_durability_revision"`
	Owner                   *BrowserActor `json:"owner"`
	PreviousOwner           *BrowserActor `json:"previous_owner"`
	Resumable               bool          `json:"resumable"`
	ExpiresAt               *time.Time    `json:"expires_at"`
	Cause                   string        `json:"cause"`
	ChangedAt               *time.Time    `json:"changed_at,omitempty"`
	EffectUnobserved        bool          `json:"effect_unobserved"`
}

// BrowserLatchDurability describes the current in-memory auto-acquire intent
// relative to its persisted settings value. Failed means its latest write
// failed and an owned retry remains pending. Unknown is used when the host has
// not confirmed a settings read, including unavailable and legacy snapshots.
// LatchDurabilityRevision orders same-owner-revision status/completion updates.
type BrowserLatchDurability string

const (
	BrowserLatchUnknown BrowserLatchDurability = "unknown"
	BrowserLatchSaved   BrowserLatchDurability = "saved"
	BrowserLatchPending BrowserLatchDurability = "pending"
	BrowserLatchFailed  BrowserLatchDurability = "failed"
)
