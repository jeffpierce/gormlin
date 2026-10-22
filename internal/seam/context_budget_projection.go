package seam

import "context"

// ContextWindowTarget identifies the selected conversation and logical model.
// It carries no client-selected agent or request-budget values.
type ContextWindowTarget struct {
	ConversationID OpaqueID
	Binding        *BindingCoordinate
	RouteModel     *RouteModelIntent
}

// ContextBudgetSnapshot is a detached read, never a new usage observation or
// admission. Running work supplies its immutable accepted settings; idle work
// resolves one current configuration and elected standing-agent revision.
type ContextBudgetSnapshot struct {
	Source          string
	ConfigRevision  ConfigRevision
	StandingAgentID OpaqueID
	OperationID     OpaqueID
	RequestSettings *ModelRequestSettings
	Compaction      ContextCompactionSettings
}

const (
	ContextBudgetCurrent     = "current_configuration"
	ContextBudgetAccepted    = "accepted_operation"
	ContextBudgetHistorical  = "historical_request"
	ContextBudgetUnavailable = "unavailable"
)

type UsageContextBudgetReader interface {
	ReadContextBudget(context.Context, ContextWindowTarget) (ContextBudgetSnapshot, error)
}

// ConversationCoordinateReader reads identity without loading transcript bodies.
type ConversationCoordinateReader interface {
	ReadConversationCoordinate(context.Context, OpaqueID) (ConversationCoordinate, error)
}
