package seam

const (
	CodeConversationMissing        Code = "ERR-CONVERSATION-MISSING"
	CodeStandingRouteStale         Code = "ERR-STANDING-ROUTE-STALE"
	CodeAttachmentStale            Code = "ERR-ATTACHMENT-STALE"
	CodeCatalogStale               Code = "ERR-CATALOG-STALE"
	CodeConversationActionConflict Code = "ERR-CONVERSATION-ACTION-CONFLICT"
	CodeConversationBusy           Code = "ERR-CONVERSATION-BUSY"
	// CodeConversationCurrent: the conversation is an agent's current (Main) one, so it cannot be archived or deleted.
	// Nothing is busy; the operator has to make another conversation current first.
	CodeConversationCurrent Code = "ERR-CONVERSATION-CURRENT"
)

// CatalogActionOwner is stamped by the host channel. The page supplies only
// command_id; endpoint fields on decoded input must be overwritten by ingress.
type CatalogActionOwner struct {
	CommandID OpaqueID        `json:"command_id"`
	Endpoint  SurfaceEndpoint `json:"-"`
}

type NewConversationCommand struct {
	CatalogActionOwner
	StandingRouteID       OpaqueID `json:"standing_route_id"`
	ExpectedRouteRevision int64    `json:"expected_route_revision"`
	Title                 string   `json:"title,omitempty"`
}

type ResumeConversationCommand struct {
	CatalogActionOwner
	ConversationID OpaqueID `json:"conversation_id"`
}

// RenameConversationCommand changes the durable catalog title without moving
// Main, an attachment, or the conversation head.
type RenameConversationCommand struct {
	CatalogActionOwner
	ConversationID           OpaqueID `json:"conversation_id"`
	ExpectedMetadataRevision int64    `json:"expected_metadata_revision"`
	Title                    string   `json:"title"`
}

type PromoteConversationCommand struct {
	CatalogActionOwner
	StandingRouteID                OpaqueID `json:"standing_route_id"`
	ExpectedRouteRevision          int64    `json:"expected_route_revision"`
	ConversationID                 OpaqueID `json:"conversation_id"`
	ExpectedHeadID                 OpaqueID `json:"expected_head_id"`
	ExpectedConversationGeneration int      `json:"expected_conversation_generation"`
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
