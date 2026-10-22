package seam

import (
	"context"
	"time"
)

// ConversationCoordinate is the catalog wire coordinate. Head and route
// revisions have different owners; neither is a provider session identity.
type ConversationCoordinate struct {
	ConversationID  OpaqueID `json:"conversation_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	HeadID          OpaqueID `json:"head_id"`
	Generation      int      `json:"generation"`
}

type StandingRoute struct {
	RouteID  OpaqueID               `json:"standing_route_id"`
	RouteKey string                 `json:"route_key"`
	Revision int64                  `json:"route_revision"`
	Target   ConversationCoordinate `json:"target"`
}

type ConversationCatalogEntry struct {
	ConversationCoordinate
	Title                string    `json:"title"`
	MetadataRevision     int64     `json:"metadata_revision"`
	RootConversationID   OpaqueID  `json:"root_conversation_id"`
	ParentConversationID *OpaqueID `json:"parent_conversation_id"`
	BranchHeadID         *OpaqueID `json:"branch_head_id"`
	CreatedAt            time.Time `json:"created_at"`
	IsCurrentMain        bool      `json:"is_current_main"`
	IsCurrentAgentMain   bool      `json:"is_current_agent_main"`
	SpawnedChild         bool      `json:"spawned_child"`
}

type ConversationCatalogQuery struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

type ConversationCatalog struct {
	Revision      int64                      `json:"catalog_revision"`
	StandingRoute StandingRoute              `json:"standing_route"`
	Conversations []ConversationCatalogEntry `json:"conversations"`
	NextCursor    *string                    `json:"next_cursor"`
}

type SurfaceEndpoint struct {
	EndpointID  OpaqueID `json:"endpoint_id"`
	Generation  int64    `json:"endpoint_generation"`
	PrincipalID OpaqueID `json:"principal_id"`
	HostID      OpaqueID `json:"host_id"`
}

type ConversationAttachment struct {
	AttachmentID         OpaqueID `json:"attachment_id"`
	Revision             int64    `json:"attachment_revision"`
	EndpointID           OpaqueID `json:"endpoint_id"`
	EndpointGeneration   int64    `json:"endpoint_generation"`
	ConversationID       OpaqueID `json:"conversation_id"`
	AcknowledgedSequence int64    `json:"acknowledged_sequence"`
	Closed               bool     `json:"closed"`
}

type ConversationMutation struct {
	ProviderEffect       *bool                            `json:"provider_effect,omitempty"`
	NativeRefresh        *NativeCatalogRefreshState       `json:"native_refresh,omitempty"`
	CommandID            OpaqueID                         `json:"command_id"`
	OperationID          OpaqueID                         `json:"operation_id"`
	TraceID              OpaqueID                         `json:"trace_id"`
	ReceiptID            OpaqueID                         `json:"receipt_id"`
	Action               string                           `json:"action"`
	CatalogRevision      int64                            `json:"catalog_revision"`
	StandingRoute        StandingRoute                    `json:"standing_route"`
	Conversation         ConversationCoordinate           `json:"conversation"`
	Attachment           *ConversationAttachment          `json:"attachment,omitempty"`
	Pinned               *bool                            `json:"pinned,omitempty"`
	Muted                *bool                            `json:"muted,omitempty"`
	PresentationRevision int64                            `json:"presentation_revision,omitempty"`
	PresentationUpdates  []ConversationPresentationUpdate `json:"presentation_updates,omitempty"`
	Workspace            *ConversationWorkspace           `json:"workspace,omitempty"`
	// Branch is set only on a gormlin.conversation.branch.v1 receipt.
	Branch    *ConversationBranchReceipt `json:"branch,omitempty"`
	CreatedAt time.Time                  `json:"created_at"`
}

type ConversationPresentationUpdate struct {
	ConversationID       OpaqueID `json:"conversation_id"`
	Pinned               bool     `json:"pinned"`
	Muted                bool     `json:"muted"`
	PresentationRevision int64    `json:"presentation_revision"`
}

// ConversationCatalogStore owns typed route/catalog/attachment mutations in
// the operational ledger. Host endpoint parameters are never page authority.
type ConversationCatalogStore interface {
	EnsureStandingRoute(context.Context) (StandingRoute, error)
	QueryConversations(context.Context, ConversationCatalogQuery) (ConversationCatalog, error)
	OpenEndpoint(context.Context, OpaqueID) (SurfaceEndpoint, error)
	CloseEndpoint(context.Context, SurfaceEndpoint) error
	NewConversation(context.Context, NewConversationCommand) (ConversationMutation, error)
	RenameConversation(context.Context, RenameConversationCommand) (ConversationMutation, error)
	ResumeConversation(context.Context, ResumeConversationCommand) (ConversationMutation, error)
	PromoteConversation(context.Context, PromoteConversationCommand) (ConversationMutation, error)
	DetachConversation(context.Context, DetachConversationCommand) (ConversationMutation, error)
	ValidateAttachment(context.Context, AttachmentCoordinate) (ConversationAttachment, error)
}

// ConversationPresentationStore owns endpoint-scoped tab state and duplicate
// admission. These methods retain host-stamped command identity and exact
// attachment/head coordinates from the catalog mutations.
type ConversationPresentationStore interface {
	SetConversationTabPreference(context.Context, ConversationTabPreferenceCommand) (ConversationMutation, error)
	DuplicateConversation(context.Context, DuplicateConversationCommand) (ConversationMutation, error)
}

type ConversationTabPreferenceCommand struct {
	CatalogActionOwner
	AttachmentID                 OpaqueID `json:"attachment_id"`
	ExpectedAttachmentRevision   int64    `json:"expected_attachment_revision"`
	ConversationID               OpaqueID `json:"conversation_id"`
	ExpectedPresentationRevision int64    `json:"expected_presentation_revision"`
	Pinned                       *bool    `json:"pinned,omitempty"`
	Muted                        *bool    `json:"muted,omitempty"`
}

type DuplicateConversationCommand struct {
	CatalogActionOwner
	AttachmentID                   OpaqueID `json:"attachment_id"`
	ExpectedAttachmentRevision     int64    `json:"expected_attachment_revision"`
	ConversationID                 OpaqueID `json:"conversation_id"`
	ExpectedHeadID                 OpaqueID `json:"expected_head_id"`
	ExpectedConversationGeneration int      `json:"expected_conversation_generation"`
	Title                          string   `json:"title,omitempty"`
}
