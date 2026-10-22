package seam

import (
	"context"
	"time"
)

// WindowConversationTab is a saved position in the operator's ordered chat set.
// Attachments are current-endpoint proof on writes; they are never persisted.
type WindowConversationTab struct {
	ConversationID     OpaqueID `json:"conversation_id"`
	AttachmentID       OpaqueID `json:"attachment_id,omitempty"`
	AttachmentRevision int64    `json:"attachment_revision,omitempty"`
}

// WindowConversationState is scoped to a host-owned logical window, not an
// endpoint/process incarnation. Tabs retain conversation IDs only.
type WindowConversationState struct {
	WindowID             OpaqueID                `json:"window_id"`
	Revision             int64                   `json:"revision"`
	Initialized          bool                    `json:"initialized"`
	Tabs                 []WindowConversationTab `json:"tabs"`
	ActiveConversationID *OpaqueID               `json:"active_conversation_id"`
	UpdatedAt            *time.Time              `json:"updated_at"`
}

type WindowConversationStateCommand struct {
	CommandID            OpaqueID                `json:"command_id"`
	ExpectedRevision     int64                   `json:"expected_revision"`
	Tabs                 []WindowConversationTab `json:"tabs"`
	ActiveConversationID *OpaqueID               `json:"active_conversation_id"`
}

type WindowConversationStateReceipt struct {
	State     WindowConversationState `json:"state"`
	CommandID OpaqueID                `json:"command_id"`
	ReceiptID OpaqueID                `json:"receipt_id"`
}

// ConversationWindowStateStore is an optional extension of the conversation
// ledger authority. The host binds each fresh endpoint to its logical window.
type ConversationWindowStateStore interface {
	BindPrimaryConversationWindow(context.Context, SurfaceEndpoint) (WindowConversationState, error)
	ReadWindowConversationState(context.Context, SurfaceEndpoint) (WindowConversationState, error)
	SetWindowConversationState(context.Context, SurfaceEndpoint, WindowConversationStateCommand) (WindowConversationStateReceipt, error)
}
