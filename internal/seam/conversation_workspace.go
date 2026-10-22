package seam

import "context"

// ConversationWorkspace is the durable per-conversation selector. Revision
// zero and an empty path mean that the conversation inherits General/boot.
type ConversationWorkspace struct {
	ConversationID OpaqueID `json:"conversation_id"`
	Revision       int64    `json:"revision"`
	Path           string   `json:"path"`
}

type SetConversationWorkspaceCommand struct {
	CatalogActionOwner
	AttachmentID               OpaqueID `json:"attachment_id"`
	ExpectedAttachmentRevision int64    `json:"expected_attachment_revision"`
	ConversationID             OpaqueID `json:"conversation_id"`
	ExpectedWorkspaceRevision  int64    `json:"expected_workspace_revision"`
	Path                       string   `json:"path"`
}

type ConversationWorkspaceStore interface {
	ReadConversationWorkspace(context.Context, OpaqueID) (ConversationWorkspace, error)
	SetConversationWorkspace(context.Context, SetConversationWorkspaceCommand) (ConversationMutation, error)
}

// ConversationWorkspaceReader is the message admission read seam. It is
// optional for isolated callers; production composition supplies the ledger
// conversation store.
type ConversationWorkspaceReader interface {
	ReadConversationWorkspace(context.Context, OpaqueID) (ConversationWorkspace, error)
}
