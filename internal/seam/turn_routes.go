package seam

import "context"

// SchemaConversationTurnRoutes reads which account, payer lane and model
// answered each past turn of one conversation. It is a read of the usage
// attempts recorded at admission - the historical truth, not today's
// configuration - so a renamed or removed account still shows what billed.
const SchemaConversationTurnRoutes = "gormlin.conversation.turn-routes.v1"

// MaxTurnRouteOperations bounds one read; the transcript asks for the turns it
// shows.
const MaxTurnRouteOperations = 512

type TurnRouteQuery struct {
	ConversationID OpaqueID   `json:"conversation_id"`
	OperationIDs   []OpaqueID `json:"operation_ids"`
}

// TurnRoute is the route coordinate of the attempt that answered one turn
// (the operation's last admitted attempt). Attempts counts every admitted
// attempt; AccountsChanged is true when those attempts did not all use one
// account, which a reader must show rather than hide.
type TurnRoute struct {
	OperationID     OpaqueID      `json:"operation_id"`
	Attempts        int           `json:"attempts"`
	AccountID       string        `json:"account_id"`
	AccountLabel    string        `json:"account_label"`
	BillingLaneID   string        `json:"billing_lane_id"`
	IntendedClass   string        `json:"intended_class"`
	ModelBindingID  string        `json:"model_binding_id"`
	VendorModelID   string        `json:"vendor_model_id"`
	RouteTypeID     string        `json:"route_type_id"`
	ExecutionMode   ExecutionMode `json:"execution_mode"`
	AccountsChanged bool          `json:"accounts_changed,omitempty"`
	// Allowance is the subscription allowance the provider reported on the
	// answering attempt's last response; absent when it reported none.
	Allowance *Allowance `json:"allowance,omitempty"`
}

type TurnRouteReply struct {
	SchemaVersion  string      `json:"schema_version"`
	ConversationID OpaqueID    `json:"conversation_id"`
	Turns          []TurnRoute `json:"turns"`
}

// TurnRouteReader is implemented by the durable usage store.
type TurnRouteReader interface {
	ReadTurnRoutes(ctx context.Context, conversationID OpaqueID, operationIDs []OpaqueID) ([]TurnRoute, error)
}
