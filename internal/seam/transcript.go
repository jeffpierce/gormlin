package seam

import "time"

// Transcript is a conversation's durable content plus its exact head.
type Transcript struct {
	Conversation Conversation
	Entries      []TranscriptEntry
	Continuation *ContinuationSnapshot
	// Recovery is host-origin context for settled attempts at this exact head.
	// It never becomes a completed transcript entry or page-controlled wire data.
	Recovery *HarnessRecovery `json:"-"`
	// HistoryFloor > 0 says this transcript was read after a saved context
	// summary: entries at or below this generation were not read, except the
	// newest one, kept so "the last message" stays exact. Such a history may
	// only reach a provider through a summary that covers at least this
	// generation; contextplan refuses it otherwise. Zero: every entry was read.
	HistoryFloor int `json:"history_floor,omitempty"`
}

type HarnessRecovery struct {
	Text         string
	AttemptCount int
	Truncated    bool
	Previous     *HarnessPreviousTurn
}

// HarnessPreviousTurn is host-observed status, never page-supplied transcript
// content. Unknown tool counts are distinct from a measured zero.
type HarnessPreviousTurn struct {
	Outcome         Outcome
	LastMessageAt   time.Time
	ToolCalls       int
	ToolReturned    int
	ToolUnknown     int
	ToolCountsKnown bool
}

// TranscriptEntry is one message identity's durable state.
//
// Not a frozen contract shape: no contract freezes a transcript
// row. The message/conversation domain owns its files;
// this is the read shape
// needed to reload a transcript after restart.
type TranscriptEntry struct {
	InboxItems             []InboxItem `json:"inbox_items,omitempty"`
	ConversationGeneration int         // Durable committed pair order; distinct from message retry generation.
	MessageID              OpaqueID
	OperationID            OpaqueID `json:"operation_id,omitempty"`
	MessageGeneration      int
	Input                  Content
	// WorkingTurns is an ordered completed-operation expansion, when retained.
	// Context consumers use it instead of duplicating Input/Response.
	WorkingTurns *WorkingTurnSequence
	// SentKeyframe is host-only request metadata retained with the operation.
	// Nil explicitly means this older operation has no recorded sent frame.
	SentKeyframe         *string                   `json:"-"`
	HostPromptAppends    []HostPromptAppend        `json:"-"`
	FinalAssistantReport *AssistantReportReference `json:"final_assistant_report,omitempty"`
	Response             *Content
	Outcome              Outcome
	PartialCommitted     bool `json:"partial_committed,omitempty"`
	ReceiptID            OpaqueID
	CreatedAt            time.Time
	// AcceptedAt is the canonical input-acceptance time when the exact
	// owning dispatch intent is uniquely retained. CreatedAt remains the
	// committed transcript row timestamp.
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
	// Provenance is host-qualified source metadata for the input half of this
	// pair. It is absent on old rows whose accepted origin was not retained.
	Provenance      *TranscriptProvenance
	AgentDefinition *AcceptedAgentDefinition
}
