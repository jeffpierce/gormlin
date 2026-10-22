package seam

import (
	"context"
	"time"
)

// PresenceState is a durable registration fact. Expired is derived by the
// reader from ExpiresAt; it is never treated as offline or as takeover proof.
type PresenceState string

const (
	PresenceRegistered     PresenceState = "registered"
	PresenceWithdrawn      PresenceState = "withdrawn"
	PresenceExpiredUnknown PresenceState = "expired_unknown"
)

const (
	CodePresenceLeaseStale   Code = "ERR-PRESENCE-LEASE-STALE"
	CodePresenceRegistration Code = "ERR-PRESENCE-REGISTRATION"
)

// AgentPresenceRegisterCommand binds a host incarnation to the current
// canonical route snapshot. GUI selection is deliberately absent. Head and
// generation are admission provenance, not a lease on the transcript head.
type AgentPresenceRegisterCommand struct {
	CommandID       OpaqueID        `json:"command_id"`
	Endpoint        SurfaceEndpoint `json:"endpoint"`
	StandingAgentID OpaqueID        `json:"standing_agent_id"`
	RouteID         OpaqueID        `json:"route_id"`
	RouteRevision   int64           `json:"route_revision"`
	ConversationID  OpaqueID        `json:"conversation_id"`
	HeadID          OpaqueID        `json:"head_id"`
	Generation      int             `json:"generation"`
	LeaseSeconds    int64           `json:"lease_seconds"`
}

type AgentPresenceRenewCommand struct {
	CommandID             OpaqueID        `json:"command_id"`
	Endpoint              SurfaceEndpoint `json:"endpoint"`
	RegistrationID        OpaqueID        `json:"registration_id"`
	ExpectedLeaseRevision int64           `json:"expected_lease_revision"`
	LeaseSeconds          int64           `json:"lease_seconds"`
}

type AgentPresenceWithdrawCommand struct {
	CommandID             OpaqueID        `json:"command_id"`
	Endpoint              SurfaceEndpoint `json:"endpoint"`
	RegistrationID        OpaqueID        `json:"registration_id"`
	ExpectedLeaseRevision int64           `json:"expected_lease_revision"`
}

type AgentPresenceView struct {
	RegistrationID  OpaqueID        `json:"registration_id"`
	PrincipalID     OpaqueID        `json:"principal_id"`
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
	ReadAgentPresenceRegistration(context.Context, SurfaceEndpoint, OpaqueID) (AgentPresenceView, error)
	ReadAgentPresencePage(context.Context, OpaqueID, []OpaqueID, string, int) (AgentPresencePage, error)
}
