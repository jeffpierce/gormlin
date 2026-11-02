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
	AttachmentID   OpaqueID `json:"attachment_id"`
	ConversationID OpaqueID `json:"conversation_id"`
}

type ConversationSelectionMutation struct {
	Selection ConversationSelection `json:"selection"`
}

type ConversationSelectionStore interface {
	ReadConversationSelection(ctx context.Context, endpoint SurfaceEndpoint) (ConversationSelection, error)
	SetConversationSelection(ctx context.Context, command ConversationSelectionCommand) (ConversationSelectionMutation, error)
}
