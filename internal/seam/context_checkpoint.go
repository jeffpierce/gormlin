package seam

import (
	"context"
	"time"
)

// ContextSummaryMethod is a checkpoint whose summary is the summarizer's lossy
// narrative and nothing else; the durable transcript keeps the exact history.
const ContextSummaryMethod = "summarize-narrative-v1"

// ContextCheckpoint is a lossy prompt projection over retained immutable source.
// It never replaces transcript messages, working turns, or inbox delivery state.
type ContextCheckpoint struct {
	ID                     OpaqueID                `json:"id"`
	ConversationID         OpaqueID                `json:"conversation_id"`
	CoveredHeadID          OpaqueID                `json:"covered_head_id"`
	CoveredGeneration      int                     `json:"covered_generation"`
	WorkingOperationID     OpaqueID                `json:"working_operation_id,omitempty"`
	CoveredWorkingSequence uint64                  `json:"covered_working_sequence,omitempty"`
	SourceWorkingRevision  uint64                  `json:"source_working_revision,omitempty"`
	SourceDigest           string                  `json:"source_digest"`
	ParentID               OpaqueID                `json:"parent_id,omitempty"`
	Method                 string                  `json:"method,omitempty"`
	Trigger                string                  `json:"trigger,omitempty"`
	Summary                string                  `json:"summary"`
	SummarizedTurns        []ContextSummarizedTurn `json:"summarized_turns"`
	EstimatedTokensBefore  int64                   `json:"estimated_tokens_before"`
	EstimatedTokensAfter   int64                   `json:"estimated_tokens_after"`
	ModelWindow            *UsageModelWindow       `json:"model_window,omitempty"`
	CreatedByOperationID   OpaqueID                `json:"created_by_operation_id"`
	SummaryUsageAttemptIDs []OpaqueID              `json:"summary_usage_attempt_ids"`
	CreatedAt              time.Time               `json:"created_at"`
}

// ContextSummarizedTurn identifies one source unit newly represented by a
// checkpoint. It contains references only, never transcript or tool bodies.
type ContextSummarizedTurn struct {
	Kind                   string     `json:"kind"`
	ConversationGeneration int        `json:"conversation_generation,omitempty"`
	MessageID              OpaqueID   `json:"message_id,omitempty"`
	OperationID            OpaqueID   `json:"operation_id,omitempty"`
	WorkingSequences       []uint64   `json:"working_sequences,omitempty"`
	InboxItemIDs           []OpaqueID `json:"inbox_item_ids,omitempty"`
	ToolCallIDs            []OpaqueID `json:"tool_call_ids,omitempty"`
}

// ContextCheckpointTarget is the accepted source head, not a GUI selection.
type ContextCheckpointTarget struct {
	ConversationID  OpaqueID
	HeadID          OpaqueID
	Generation      int
	OperationID     OpaqueID
	WorkingRevision uint64
}

type ContextCheckpointStore interface {
	LoadContextCheckpoint(context.Context, ContextCheckpointTarget) (*ContextCheckpoint, error)
	SaveContextCheckpoint(context.Context, ContextCheckpointTarget, ContextCheckpoint) error
}

// ContextCheckpointStatus deliberately excludes summary and transcript bodies.
type ContextCheckpointStatus struct {
	Compatibility          string    `json:"compatibility"`
	CompatibilityCause     string    `json:"compatibility_cause,omitempty"`
	ID                     OpaqueID  `json:"id"`
	CoveredGeneration      int       `json:"covered_generation"`
	CoveredWorkingSequence uint64    `json:"covered_working_sequence"`
	EstimatedTokensBefore  int64     `json:"estimated_tokens_before"`
	EstimatedTokensAfter   int64     `json:"estimated_tokens_after"`
	CreatedAt              time.Time `json:"created_at"`
}

type ContextCheckpointStatusReader interface {
	ReadContextCheckpointStatus(context.Context, AttachmentCoordinate) (*ContextCheckpointStatus, error)
}
