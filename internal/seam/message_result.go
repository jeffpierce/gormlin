package seam

// Result is gormlin.message.result.v1 (wire-contract.v1.md:91-107).
//
// A completed result must name ActualBinding even when it equals the intended
// binding, and must not report the intended route as actual when the provider
// was not reached (wire-contract.v1.md:107).
type Result struct {
	WorkingTurns         *WorkingTurnSequence      `json:"working_turns,omitempty"`
	FinalAssistantReport *AssistantReportReference `json:"final_assistant_report,omitempty"`
	// SentKeyframe is the exact last ordinary user-turn frame sent by this
	// operation. Nil means no frame was observed (including legacy records).
	SentKeyframe      *string            `json:"-"`
	HostPromptAppends []HostPromptAppend `json:"-"`
	Envelope

	StandingAgentID   OpaqueID `json:"standing_agent_id"`
	ConversationID    OpaqueID `json:"conversation_id"`
	MessageID         OpaqueID `json:"message_id"`
	MessageGeneration int      `json:"message_generation"`
	Outcome           Outcome  `json:"outcome"`
	// Response is canonical assistant content for completed outcomes and the
	// retained partial for non-completed operations that advanced the head.
	Response         *Content `json:"response"`
	PartialCommitted bool     `json:"partial_committed,omitempty"`
	// ConversationHeadID is the committed head for a completed outcome and the
	// last known head otherwise. On the path into MessageStore.CommitCompleted
	// it still carries the pre-commit head; see that method's CAS contract.
	ConversationHeadID OpaqueID `json:"conversation_head_id"`
	// ConversationGeneration is the committed generation, or the last known
	// generation for a non-completed outcome.
	ConversationGeneration int `json:"conversation_generation"`
	// ActualBinding is the exact coordinate used, or null if dispatch never
	// began.
	ActualBinding    *BindingCoordinate    `json:"actual_binding"`
	ActualRouteModel *RouteModelCoordinate `json:"actual_route_model,omitempty"`
	RequestSettings  *ModelRequestSettings `json:"request_settings,omitempty"`
	// DeferredTools is which tools this operation advertised: absent when the
	// operation deferred nothing.
	DeferredTools *DeferredToolsTurn `json:"deferred_tools,omitempty"`
	StreamID      OpaqueID           `json:"stream_id"`
	// LastSequence is a pointer because sequence starts at 0, so a zero value
	// cannot also mean "no stream event was emitted".
	LastSequence *int64   `json:"last_sequence"`
	ReceiptID    OpaqueID `json:"receipt_id"`
	// Error is a typed error for every non-completed outcome and null for
	// completed.
	Error *TypedError `json:"error"`
}
