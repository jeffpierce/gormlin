package seam

import "context"

// ContextWindowTarget identifies the selected conversation and logical model.
// It carries no client-selected agent or request-budget values.
type ContextWindowTarget struct {
	ConversationID OpaqueID
	Binding        *BindingCoordinate
	RouteModel     *RouteModelIntent
	// WindowTokens is the raw window the caller already resolved for this
	// target, in the units of DispatchContextBudget.WindowTokens. 0 asks the
	// next-request estimate to resolve it from the measurement and the shared
	// order. It sizes the built-in guide the estimate counts; it is not read
	// as a budget or a selection.
	WindowTokens int64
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
