package seam

const (
	CodeConversationMissing        Code = "ERR-CONVERSATION-MISSING"
	CodeStandingRouteStale         Code = "ERR-STANDING-ROUTE-STALE"
	CodeAttachmentStale            Code = "ERR-ATTACHMENT-STALE"
	CodeCatalogStale               Code = "ERR-CATALOG-STALE"
	CodeConversationActionConflict Code = "ERR-CONVERSATION-ACTION-CONFLICT"
	CodeConversationBusy           Code = "ERR-CONVERSATION-BUSY"
)

// CatalogActionOwner is stamped by the host channel. The page supplies only
// command_id; endpoint fields on decoded input must be overwritten by ingress.
type CatalogActionOwner struct {
	CommandID OpaqueID        `json:"command_id"`
	Endpoint  SurfaceEndpoint `json:"-"`
}

// NewConversationCommand starts a conversation with the agent of the chat the
// operator was in. It moves no agent's Main.
type NewConversationCommand struct {
	CatalogActionOwner
	Title string `json:"title,omitempty"`
	// FromConversationID is the chat the operator was in when they asked for a
	// new one; the new chat has that chat's agent and starts on its saved model.
	// Empty means Prime's Main.
	FromConversationID OpaqueID `json:"from_conversation_id,omitempty"`
}

type ResumeConversationCommand struct {
	CatalogActionOwner
	ConversationID OpaqueID `json:"conversation_id"`
}

// RenameConversationCommand changes the durable catalog title without moving
// Main, an attachment, or the conversation head. It applies to the title as it
// is now.
type RenameConversationCommand struct {
	CatalogActionOwner
	ConversationID OpaqueID `json:"conversation_id"`
	Title          string   `json:"title"`
}

// PromoteConversationCommand makes the conversation the prime agent's Main as
// the route and conversation are when the host applies it.
type PromoteConversationCommand struct {
	CatalogActionOwner
	ConversationID OpaqueID `json:"conversation_id"`
}

type DetachConversationCommand struct {
	CatalogActionOwner
	AttachmentID OpaqueID `json:"attachment_id"`
}

type AttachmentCoordinate struct {
	Endpoint           SurfaceEndpoint `json:"-"`
	AttachmentID       OpaqueID        `json:"attachment_id"`
	AttachmentRevision int64           `json:"attachment_revision"`
	ConversationID     OpaqueID        `json:"conversation_id"`
}
