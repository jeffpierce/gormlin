package seam

import (
	"context"
	"time"
)

// AgentRouteMutation is the durable receipt for selecting a configured
// standing agent's canonical conversation. StandingRoute on ConversationMutation
// remains the prime route for compatibility with the existing catalog wire.
type AgentRouteMutation struct {
	CommandID       OpaqueID      `json:"command_id"`
	OperationID     OpaqueID      `json:"operation_id"`
	TraceID         OpaqueID      `json:"trace_id"`
	ReceiptID       OpaqueID      `json:"receipt_id"`
	Action          string        `json:"action"`
	CatalogRevision int64         `json:"catalog_revision"`
	AgentRoute      StandingRoute `json:"agent_route"`
	CreatedAt       time.Time     `json:"created_at"`
}

// SelectAgentRouteCommand changes one non-prime agent route by exact target
// head CAS. ExpectedRouteRevision is zero only when the route is absent.
type SelectAgentRouteCommand struct {
	CatalogActionOwner
	StandingAgentID                OpaqueID `json:"standing_agent_id"`
	ExpectedRouteRevision          int64    `json:"expected_route_revision"`
	ConversationID                 OpaqueID `json:"conversation_id"`
	ExpectedHeadID                 OpaqueID `json:"expected_head_id"`
	ExpectedConversationGeneration int      `json:"expected_conversation_generation"`
}

type AgentRouteDiagnostic struct {
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Reason          string   `json:"reason"`
	// DefinitionRefused marks an agent whose definition can't be read (a
	// ListStandingAgents refusal). Host presence warns the operator about it.
	DefinitionRefused bool `json:"definition_refused,omitempty"`
}

type AgentRouteAmbiguity struct {
	StandingAgentID OpaqueID   `json:"standing_agent_id"`
	ConversationIDs []OpaqueID `json:"conversation_ids"`
}

// AgentRouteEnsureReport preserves per-agent ambiguity/unaddressability while
// allowing other configured identities to initialize successfully.
type AgentRouteEnsureReport struct {
	ConfigRevision uint64                 `json:"config_revision"`
	Initialized    []StandingRoute        `json:"initialized"`
	Unaddressable  []AgentRouteDiagnostic `json:"unaddressable"`
	Ambiguous      []AgentRouteAmbiguity  `json:"ambiguous"`
}

type AgentRouteStore interface {
	ReadAgentRoute(context.Context, OpaqueID) (StandingRoute, error)
	ReadAgentRoutes(context.Context, []OpaqueID) (int64, map[OpaqueID]StandingRoute, map[OpaqueID]string, error)
	EnsureConfiguredAgentRoutes(context.Context) (AgentRouteEnsureReport, error)
	SelectAgentRoute(context.Context, SelectAgentRouteCommand) (AgentRouteMutation, error)
}
