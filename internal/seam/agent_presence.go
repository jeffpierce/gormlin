package seam

import (
	"context"
	"time"
)

// PresenceState is a durable registration fact. Expired is derived by the
// reader from ExpiresAt; it is never treated as offline or as takeover proof.
type PresenceState string

const (
	PresenceRegistered        PresenceState = "registered"
	PresenceWithdrawn         PresenceState = "withdrawn"
	PresenceExpiredUnobserved PresenceState = "expired_unobserved"
)

const (
	CodePresenceLeaseStale   Code = "ERR-PRESENCE-LEASE-STALE"
	CodePresenceRegistration Code = "ERR-PRESENCE-REGISTRATION"
)

// AgentPresenceRegisterCommand binds a host incarnation to the agent's
// canonical route as it is when the host applies it. GUI selection is
// deliberately absent; the registration records the route, head and
// generation it found, as provenance, not as a lease on the transcript head.
type AgentPresenceRegisterCommand struct {
	CommandID       OpaqueID        `json:"command_id"`
	Endpoint        SurfaceEndpoint `json:"endpoint"`
	StandingAgentID OpaqueID        `json:"standing_agent_id"`
	LeaseSeconds    int64           `json:"lease_seconds"`
}

// AgentPresenceRenewCommand extends the registration from now, whatever state
// its lease is in.
type AgentPresenceRenewCommand struct {
	CommandID      OpaqueID        `json:"command_id"`
	Endpoint       SurfaceEndpoint `json:"endpoint"`
	RegistrationID OpaqueID        `json:"registration_id"`
	LeaseSeconds   int64           `json:"lease_seconds"`
}

// AgentPresenceWithdrawCommand ends the registration; one already withdrawn
// answers with its current state.
type AgentPresenceWithdrawCommand struct {
	CommandID      OpaqueID        `json:"command_id"`
	Endpoint       SurfaceEndpoint `json:"endpoint"`
	RegistrationID OpaqueID        `json:"registration_id"`
}

type AgentPresenceView struct {
	RegistrationID  OpaqueID        `json:"registration_id"`
	StandingAgentID OpaqueID        `json:"standing_agent_id"`
	RouteID         OpaqueID        `json:"route_id"`
	RouteRevision   int64           `json:"route_revision"`
	ConversationID  OpaqueID        `json:"conversation_id"`
	HeadID          OpaqueID        `json:"head_id"`
	Generation      int             `json:"generation"`
	Endpoint        SurfaceEndpoint `json:"endpoint"`
	LeaseRevision   int64           `json:"lease_revision"`
	State           PresenceState   `json:"state"`
	ExpiresAt       time.Time       `json:"expires_at"`
	RenewedAt       time.Time       `json:"renewed_at"`
	WithdrawnAt     *time.Time      `json:"withdrawn_at,omitempty"`
	ObservedAt      time.Time       `json:"observed_at"`
}

type AgentPresenceMutation struct {
	CommandID    OpaqueID          `json:"command_id"`
	ReceiptID    OpaqueID          `json:"receipt_id"`
	Action       string            `json:"action"`
	Registration AgentPresenceView `json:"registration"`
	CreatedAt    time.Time         `json:"created_at"`
}

type AgentPresencePage struct {
	Registrations []AgentPresenceView `json:"registrations"`
	NextCursor    *string             `json:"next_cursor,omitempty"`
	ObservedAt    time.Time           `json:"observed_at"`
}

type AgentPresenceStore interface {
	RegisterAgentPresence(context.Context, AgentPresenceRegisterCommand) (AgentPresenceMutation, error)
	RenewAgentPresence(context.Context, AgentPresenceRenewCommand) (AgentPresenceMutation, error)
	WithdrawAgentPresence(context.Context, AgentPresenceWithdrawCommand) (AgentPresenceMutation, error)
	ReadAgentPresenceRegistration(context.Context, OpaqueID) (AgentPresenceView, error)
	ReadAgentPresencePage(context.Context, []OpaqueID, string, int) (AgentPresencePage, error)
}
