package seam

import (
	"time"
)

const (
	LiveControlQueued             = "queued"
	LiveControlDelivered          = "delivered"
	SteerBoundaryToolRound        = "tool_round"
	SteerBoundaryTerminalResponse = "terminal_response"
	SteerDeliveryQueuedBoundary   = "queued_boundary"
)

// LiveHostState describes the ordinary accepted operation independently of its
// latest provider request. Native capability remains in ProviderLiveState.
type LiveHostState struct {
	Phase                   string `json:"phase"`
	CanQueueSteer           bool   `json:"can_queue_steer"`
	QueuedCorrections       int    `json:"queued_corrections"`
	ProviderAttemptFinished bool   `json:"provider_attempt_finished"`
}

// QueuedSteerDelivery distinguishes queue admission and request handoff. A
// handoff is possible provider effect, never a native acknowledgement or proof
// of semantic compliance. Pending fields/timestamps remain absent until known.
type QueuedSteerDelivery struct {
	Mode                   string        `json:"mode"`
	QueueSequence          uint64        `json:"queue_sequence"`
	QueuedAt               time.Time     `json:"queued_at"`
	Boundary               InboxBoundary `json:"boundary,omitempty"`
	SourceUsageAttemptID   OpaqueID      `json:"source_usage_attempt_id"`
	DeliveryUsageAttemptID OpaqueID      `json:"delivery_usage_attempt_id,omitempty"`
	DeliveryInvocationID   OpaqueID      `json:"delivery_invocation_id,omitempty"`
	HandedAt               time.Time     `json:"handed_at,omitzero"`
}
