package seam

import (
	"context"
	"time"
)

// ActiveWorkState is the host-owned state of a durably admitted operation.
// Terminal operations disappear from this read model; they remain in their
// normal receipt/history authorities.
type ActiveWorkState string

const (
	ActiveWorkQueued       ActiveWorkState = "queued"
	ActiveWorkRunning      ActiveWorkState = "running"
	ActiveWorkOperatorWait ActiveWorkState = "operator_wait"
	ActiveWorkCancelling   ActiveWorkState = "cancelling"
)

const MaxActiveWorkItems = 100

type ActiveWorkItem struct {
	OperationID     OpaqueID        `json:"operation_id"`
	AttemptID       OpaqueID        `json:"attempt_id,omitempty"`
	ConfigRevision  ConfigRevision  `json:"config_revision"`
	StandingAgentID OpaqueID        `json:"standing_agent_id"`
	ConversationID  OpaqueID        `json:"conversation_id"`
	State           ActiveWorkState `json:"state"`
	AcceptedAt      time.Time       `json:"accepted_at"`
	// ProviderWait is present only while this running operation is held
	// before its next provider request by its exact account/route pace. It
	// is presentation evidence, never resend authority.
	ProviderWait *ProviderRouteWait `json:"provider_wait,omitempty"`
}

// ProviderRouteWait reasons.
// ProviderWaitReason is why a provider-route wait exists.
type ProviderWaitReason string

const (
	ProviderWaitCooldown ProviderWaitReason = "provider_cooldown" // observed provider failure paced the exact route
	ProviderWaitPace     ProviderWaitReason = "account_pace"      // ordinary per-account request spacing
)

// ProviderRouteWait is the current-host observation of a provider-route wait:
// why it waits, the provider evidence that started it, and when the next
// request may start. Until is the host's current schedule; a later 429 on the
// same route may extend it. A restart clears it (the pacer is in memory).
type ProviderRouteWait struct {
	Reason          ProviderWaitReason `json:"reason"`
	AccountID       OpaqueID           `json:"account_id"`
	RouteInstanceID OpaqueID           `json:"route_instance_id"`
	ProviderStatus  int                `json:"provider_status,omitempty"`
	// ProviderCause names observed rate-limit or server-error evidence, including
	// typed_rate_limit and gemini_in_band_server_error when HTTP itself was 200.
	ProviderCause string `json:"provider_cause,omitempty"`
	// DelaySource is retry_after when the provider's retry delay set the
	// wait, backoff when Gormlin's exponential backoff did.
	DelaySource  string    `json:"delay_source,omitempty"`
	RetryAfterMS *int64    `json:"retry_after_ms,omitempty"`
	WaitingSince time.Time `json:"waiting_since"`
	Until        time.Time `json:"until"`
	QueueDepth   int       `json:"queue_depth"`
}

// AgentActivitySnapshot is a bounded, host-local read. Available is false
// when this authority cannot prove journal-backed activity or is closing;
// empty Operations must never be interpreted as an idle proof in that case.
type AgentActivitySnapshot struct {
	StandingAgentID  OpaqueID         `json:"standing_agent_id"`
	ConversationID   OpaqueID         `json:"conversation_id"`
	Scope            string           `json:"scope"`
	AllConversations bool             `json:"all_conversations"`
	Operations       []ActiveWorkItem `json:"operations"`
	ObservedAt       time.Time        `json:"observed_at"`
	Available        bool             `json:"available"`
	Closing          bool             `json:"closing"`
	Truncated        bool             `json:"truncated"`
}

type AgentActivityReader interface {
	ReadActiveWork(context.Context, OpaqueID, OpaqueID) (AgentActivitySnapshot, error)
	ReadAgentWork(context.Context, OpaqueID) (AgentActivitySnapshot, error)
}
