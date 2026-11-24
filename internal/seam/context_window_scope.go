package seam

import "context"

// ContextWindowRuleSmallestMember is the legacy raw-window scope value.
const ContextWindowRuleSmallestMember = "smallest_member_window"

// ContextWindowRuleTightestUsable compares members after their own policy and reserve.
const ContextWindowRuleTightestUsable = "tightest_usable_capacity"

// ContextMeasurementNextRequestEstimate marks Status "estimated" on the Chat
// meter when no provider has reported an input count for the conversation:
// InputTokens is Gormlin's estimate of the next request (system prompt, the
// admitted tool catalog and the transcript).
const ContextMeasurementNextRequestEstimate = "next_request_estimate"

// ContextWindowScope says which member's usable capacity measures a pool or
// Auto choice. An unavailable denominator has no member/window and names why.
type ContextWindowScope struct {
	PoolID       string `json:"pool_id"`
	PoolName     string `json:"pool_name"`
	Rule         string `json:"rule"`
	Members      int    `json:"members"`
	Admissible   int    `json:"admissible"`
	ModelID      string `json:"model_id,omitempty"`
	WindowTokens int64  `json:"window_tokens,omitempty"`
	UsableTokens int64  `json:"usable_tokens,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// ContextRequestEstimate is the message authority's local estimate of a
// conversation's next request. It makes no provider call and admits nothing.
type ContextRequestEstimate struct {
	InputTokens    int64
	ToolTokens     int64
	HistoryEntries int
	Coordinate     ConversationCoordinate
	ConfigRevision ConfigRevision
	ExecutionMode  ExecutionMode
	CheckpointID   OpaqueID
}

// UsageContextEstimator is the optional estimate the Chat meter uses when no
// provider count exists for the conversation.
type UsageContextEstimator interface {
	EstimateNextRequest(context.Context, ContextWindowTarget) (ContextRequestEstimate, error)
}

// NativeHistoryImportTokens is the most saved history a native route sends
// when it cannot resume its own thread and imports the transcript into a new
// one: half the model window. The route's import and the meter's estimate of
// the next request both use this one rule.
func NativeHistoryImportTokens(windowTokens int64) int64 {
	return windowTokens / 2
}

// UsageContextCheckpointReader tells the Chat meter about the conversation's
// newest usable saved summary, so a provider count made before the chat was
// compacted is not shown as its current size. Nil means no summary applies.
type UsageContextCheckpointReader interface {
	LatestContextCheckpoint(context.Context, OpaqueID) (*ContextCheckpoint, error)
}
