package seam

import "context"

// WorkingTurnSequence is host-owned ordinary-provider context for one accepted
// operation. It never replaces accepted Input or arrives from a caller DTO.
// Sequence zero is the immutable accepted user input; journal rows start at one.
type WorkingTurnSequence struct {
	Revision uint64        `json:"revision"`
	Turns    []WorkingTurn `json:"turns"`
}

type WorkingTurnRole string

const (
	WorkingTurnUser      WorkingTurnRole = "user"
	WorkingTurnAssistant WorkingTurnRole = "assistant"
)

type WorkingTurn struct {
	Sequence             uint64                   `json:"sequence"`
	Role                 WorkingTurnRole          `json:"role"`
	Content              Content                  `json:"content"`
	SourceUsageAttemptID OpaqueID                 `json:"source_usage_attempt_id,omitempty"`
	ControlLinks         []WorkingTurnControlLink `json:"control_links,omitempty"`
}

type WorkingTurnControlLink struct {
	InboxProvenance        *TranscriptProvenance `json:"inbox_provenance,omitempty"`
	InboxItemID            OpaqueID              `json:"inbox_item_id,omitempty"`
	InboxEditedBy          OpaqueID              `json:"inbox_edited_by,omitempty"`
	InboxDeliveryState     InboxState            `json:"inbox_delivery_state,omitempty"`
	InboxOrigin            InboxOrigin           `json:"inbox_origin,omitempty"`
	InboxSourceRef         string                `json:"inbox_source_ref,omitempty"`
	InboxChildResult       *InboxChildResult     `json:"inbox_child_result,omitempty"`
	InboxTransport         string                `json:"inbox_transport,omitempty"`
	InboxBlockStart        int                   `json:"inbox_block_start,omitempty"`
	InboxBlockCount        int                   `json:"inbox_block_count,omitempty"`
	CommandID              OpaqueID              `json:"command_id"`
	ReceiptID              OpaqueID              `json:"receipt_id"`
	QueueSequence          uint64                `json:"queue_sequence"`
	Boundary               InboxBoundary         `json:"boundary"`
	DeliveryUsageAttemptID OpaqueID              `json:"delivery_usage_attempt_id"`
}

// AppendWorkingTurns appends contiguous immutable rows under the original
// accepted operation. The store requalifies accepted source/usage and control
// links, CASes ExpectedRevision, and treats exact repetition as readback only.
// No journal call dispatches work or automatically resumes a cold operation.
type WorkingTurnAppend struct {
	Target           LiveControlTarget
	ExpectedRevision uint64
	Turns            []WorkingTurn
}
type WorkingTurnJournal interface {
	AppendWorkingTurns(context.Context, WorkingTurnAppend) (uint64, error)
}
