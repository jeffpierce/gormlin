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
	AttachmentID              OpaqueID `json:"attachment_id"`
	ConversationID            OpaqueID `json:"conversation_id"`
	ExpectedWorkspaceRevision int64    `json:"expected_workspace_revision"`
	Path                      string   `json:"path"`
}

// SchemaConversationWorkspace names the repository-selector read and set exchange.
const SchemaConversationWorkspace = "gormlin.conversation.workspace.v1"

// WorkspaceAction is the verb of a repository-selector request: read on a
// query, set on a command.
type WorkspaceAction string

const (
	WorkspaceActionRead WorkspaceAction = "read"
	WorkspaceActionSet  WorkspaceAction = "set"
)

// ConversationWorkspaceScope names the attached conversation a read is for.
type ConversationWorkspaceScope struct {
	AttachmentID   OpaqueID `json:"attachment_id"`
	ConversationID OpaqueID `json:"conversation_id"`
}

// ConversationWorkspaceRequest is the one request shape the route decodes; the
// page sends a scope on read and a full command on set.
type ConversationWorkspaceRequest struct {
	Action WorkspaceAction `json:"action"`
	SetConversationWorkspaceCommand
}

// ConversationWorkspaceReadReply is the repository selector as observed.
type ConversationWorkspaceReadReply struct {
	SchemaVersion string                `json:"schema_version"`
	Workspace     ConversationWorkspace `json:"workspace"`
}

// ConversationWorkspaceSetReply is the receipt for an accepted set.
type ConversationWorkspaceSetReply struct {
	SchemaVersion string                 `json:"schema_version"`
	CommandID     OpaqueID               `json:"command_id"`
	ReceiptID     OpaqueID               `json:"receipt_id"`
	Workspace     *ConversationWorkspace `json:"workspace"`
}

type ConversationWorkspaceStore interface {
	ReadConversationWorkspace(context.Context, OpaqueID) (ConversationWorkspace, error)
	SetConversationWorkspace(context.Context, SetConversationWorkspaceCommand) (ConversationMutation, error)
}

// ConversationWorkspaceReader is the message admission read seam. It is
// optional for isolated callers; production composition supplies the
// conversation store.
type ConversationWorkspaceReader interface {
	ReadConversationWorkspace(context.Context, OpaqueID) (ConversationWorkspace, error)
}
