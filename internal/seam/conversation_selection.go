package seam

import (
	"context"
	"time"
)

// ConversationSelection is presentation state scoped to one principal. A nil
// ConversationID means that no preference has been saved yet.
type ConversationSelection struct {
	ConversationID *OpaqueID  `json:"conversation_id"`
	Revision       int64      `json:"revision"`
	UpdatedAt      *time.Time `json:"updated_at"`
}

type ConversationSelectionCommand struct {
	CatalogActionOwner
	AttachmentID               OpaqueID `json:"attachment_id"`
	ExpectedAttachmentRevision int64    `json:"expected_attachment_revision"`
	ConversationID             OpaqueID `json:"conversation_id"`
	ExpectedSelectionRevision  int64    `json:"expected_selection_revision"`
}

type ConversationSelectionMutation struct {
	CommandID   OpaqueID              `json:"command_id"`
	OperationID OpaqueID              `json:"operation_id"`
	TraceID     OpaqueID              `json:"trace_id"`
	ReceiptID   OpaqueID              `json:"receipt_id"`
	Action      string                `json:"action"`
	Selection   ConversationSelection `json:"selection"`
	CreatedAt   time.Time             `json:"created_at"`
}

type ConversationSelectionStore interface {
	ReadConversationSelection(ctx context.Context, endpoint SurfaceEndpoint) (ConversationSelection, error)
	SetConversationSelection(ctx context.Context, command ConversationSelectionCommand) (ConversationSelectionMutation, error)
}
