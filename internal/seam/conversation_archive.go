package seam

import "context"

// Schema names for the archive surface; the bridge routes them.
const (
	SchemaConversationArchive   = "gormlin.conversation.archive.v1"
	SchemaConversationUnarchive = "gormlin.conversation.unarchive.v1"
	SchemaConversationDelete    = "gormlin.conversation.delete.v1"
	SchemaConversationArchived  = "gormlin.conversation.archived.v1"
)

const (
	CodeArchiveDeleteKept Code = "ERR-ARCHIVE-DELETE-KEPT"
	CodeArchiveItemGone   Code = "ERR-ARCHIVE-ITEM-GONE"
)

// ArchiveAction is what an archive-surface command did.
type ArchiveAction string

const (
	ArchiveActionArchive   ArchiveAction = "archive"
	ArchiveActionUnarchive ArchiveAction = "unarchive"
	ArchiveActionDelete    ArchiveAction = "delete"
)

// ConversationArchiveCommand names one conversation to archive, unarchive or
// delete. By is who asked: "operator" from the window, the agent id from a tool.
// ActingOperationID is the running reply whose tool asked, set by the host.
type ConversationArchiveCommand struct {
	ConversationID    OpaqueID `json:"conversation_id"`
	ArchiveMonth      string   `json:"archive_month,omitempty"`
	By                string   `json:"by"`
	ActingOperationID OpaqueID `json:"-"`
}

// ArchivedConversation is one conversation whose transcript sits in
// transcripts/archive/<YYYY-MM>/ (or flat in transcripts/archive/ until the boot mover files it).
// Month is the month the list groups it under (YYYY-MM, local time): the month folder it is in, else
// the month of its last activity. ArchivedAt is when it was archived (RFC 3339), empty when unknown
// (an archive made before archives were compressed).
type ArchivedConversation struct {
	ConversationID  OpaqueID `json:"conversation_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Title           string   `json:"title"`
	Kind            string   `json:"kind"`
	Generation      int      `json:"generation"`
	CreatedAt       string   `json:"created_at"`
	Month           string   `json:"month"`
	ArchivedAt      string   `json:"archived_at,omitempty"`
}

// ConversationArchiveReply is what an archive, unarchive or delete did.
// AppliesAfterReply is set when the reply that asked is itself writing into the
// conversation: the action is applied as soon as that reply finishes.
type ConversationArchiveReply struct {
	ConversationID    OpaqueID      `json:"conversation_id"`
	Action            ArchiveAction `json:"action"`
	Title             string        `json:"title"`
	Kind              string        `json:"kind"`
	AppliesAfterReply bool          `json:"applies_after_reply,omitempty"`
}

// ArchivedConversationList is the archive folder read on demand.
type ArchivedConversationList struct {
	Conversations []ArchivedConversation `json:"conversations"`
	// Truncated is true when the folder holds more than the list bound.
	Truncated   bool   `json:"truncated"`
	NextCursor  string `json:"next_cursor,omitempty"`
	CursorReset bool   `json:"cursor_reset,omitempty"`
}

// ConversationArchivePager supports navigation through the entire archive.
type ConversationArchivePager interface {
	ListArchivedConversationPage(context.Context, string) (ArchivedConversationList, error)
}

// ConversationArchiveStore moves conversation transcripts in and out of
// transcripts/archive/ and deletes them. Nothing here runs by itself.
type ConversationArchiveStore interface {
	ArchiveConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	UnarchiveConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	DeleteConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	ListArchivedConversations(context.Context) (ArchivedConversationList, error)
}
