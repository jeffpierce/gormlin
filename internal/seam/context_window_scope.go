package seam

import "context"

// ContextWindowRuleSmallestMember is the one window rule for a pool or Auto
// choice on the Chat meter: the smallest window among the members the chooser
// would use, so the reading is how full the tightest model that could serve
// the next message would be.
const ContextWindowRuleSmallestMember = "smallest_member_window"

// ContextMeasurementNextRequestEstimate marks Status "estimated" on the Chat
// meter when no provider has reported an input count for the conversation:
// InputTokens is Gormlin's estimate of the next request (system prompt, the
// admitted tool catalog and the transcript).
const ContextMeasurementNextRequestEstimate = "next_request_estimate"

// ContextWindowScope says which member's window measures a pool or Auto
// choice. ModelID and WindowTokens are empty only when no member is
// admissible; Reason then says why.
type ContextWindowScope struct {
	PoolID       string `json:"pool_id"`
	PoolName     string `json:"pool_name"`
	Rule         string `json:"rule"`
	Members      int    `json:"members"`
	Admissible   int    `json:"admissible"`
	ModelID      string `json:"model_id,omitempty"`
	WindowTokens int64  `json:"window_tokens,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// ContextRequestEstimate is the message authority's local estimate of a
// conversation's next request. It makes no provider call and admits nothing.
type ContextRequestEstimate struct {
	InputTokens    int64
	ToolTokens     int64
	HistoryEntries int
}

// UsageContextEstimator is the optional estimate the Chat meter uses when no
// provider count exists for the conversation.
type UsageContextEstimator interface {
	EstimateNextRequest(ctx context.Context, conversationID OpaqueID) (ContextRequestEstimate, error)
}
