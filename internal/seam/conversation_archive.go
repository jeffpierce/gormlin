package seam

import "context"

// ConversationArchiveCommand names one conversation to archive, unarchive or
// delete. By is who asked: "operator" from the window, the agent id from a tool.
type ConversationArchiveCommand struct {
	ConversationID OpaqueID `json:"conversation_id"`
	By             string   `json:"by"`
}

// ArchivedConversation is one conversation whose transcript sits in
// transcripts/archive/.
type ArchivedConversation struct {
	ConversationID  OpaqueID `json:"conversation_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Title           string   `json:"title"`
	Kind            string   `json:"kind"`
	Generation      int      `json:"generation"`
	CreatedAt       string   `json:"created_at"`
}

// ConversationArchiveReply is what an archive, unarchive or delete did.
type ConversationArchiveReply struct {
	ConversationID OpaqueID `json:"conversation_id"`
	Action         string   `json:"action"`
	Title          string   `json:"title"`
	Kind           string   `json:"kind"`
}

// ArchivedConversationList is the archive folder read on demand.
type ArchivedConversationList struct {
	Conversations []ArchivedConversation `json:"conversations"`
	// Truncated is true when the folder holds more than the list bound.
	Truncated bool `json:"truncated"`
}

// ConversationArchiveStore moves conversation transcripts in and out of
// transcripts/archive/ and deletes them. Nothing here runs by itself.
type ConversationArchiveStore interface {
	ArchiveConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	UnarchiveConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	DeleteConversation(context.Context, ConversationArchiveCommand) (ConversationArchiveReply, error)
	ListArchivedConversations(context.Context) (ArchivedConversationList, error)
}
